package subtitles

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/hajimehoshi/go-mp3"
)

// Audio spot-check (#75): without a reference track, a subtitle's timing is
// checked against the film's own audio. Plex's transcoder serves a few clips
// as MP3 (ReadAudio); in each, the speech energy is compared with the cues over
// shifts of ±SpotShift (Spot), and the clips' best shifts give a confidence %
// (Confidence).
const (
	SpotClips  = 8      // clips per film at most: many have no clear speech
	SpotLength = 30_000 // ms per clip: long enough that music or an effect doesn't decide it
	SpotShift  = 2_000  // ms searched each way
	frameMS    = 20
)

// Clip is the speech energy of a stretch of audio: one value per 20 ms frame from Start (ms).
type Clip struct {
	Start  int
	Energy []float64
}

// SpotOffsets picks where the clips start (ms) in a film of duration ms: one
// at random in each of SpotClips equal parts of its middle 80 % (no dialogue
// in the credits), fewer parts when it is short. Nil under two clips.
func SpotOffsets(duration int, rnd *rand.Rand) []int {
	n := min(SpotClips, duration*8/10/SpotLength)
	if n < 2 {
		return nil
	}
	from, q := duration/10, duration*8/10/n
	out := make([]int, n)
	for i := range out {
		out[i] = from + i*q + rnd.IntN(q-SpotLength+1)
	}
	return out
}

// ReadAudio reads the first audio track of a Matroska stream, MP3 (what
// Plex's transcoder sends, see plex.AudioClip) or PCM, until it holds length
// ms, and returns its speech energy. Start is the first block's timestamp:
// the file's own time when Plex keeps its timestamps (copyts).
func ReadAudio(ctx context.Context, r io.Reader, length int) (Clip, error) {
	br := bufio.NewReaderSize(r, 256<<10)
	timescale, cluster := int64(1_000_000), int64(0)
	var audio *mkvTrack
	var e energy
	var mp3Data []byte // MP3 frames, decoded once there are enough
	for {
		if err := ctx.Err(); err != nil {
			return Clip{}, err
		}
		id, size, err := header(br)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				err = io.ErrUnexpectedEOF
			}
			return Clip{}, fmt.Errorf("audio: %w after %d ms", err, e.ms())
		}
		switch id {
		case idSegment, idCluster, idBlockGroup:
			continue // enter: its children follow
		}
		if size < 0 {
			return Clip{}, fmt.Errorf("mkv: element %x of unknown size", id)
		}
		keep := id == idInfo || id == idTracks || id == idTimestamp || id == idSimpleBlock || id == idBlock
		if keep && (id == idSimpleBlock || id == idBlock) && size > 64<<10 {
			head, _ := br.Peek(8) // big blocks are video: look at the track number only
			num, _, _, ok := block(head)
			keep = ok && audio != nil && num == audio.number
		}
		if !keep {
			if _, err := br.Discard(int(size)); err != nil {
				return Clip{}, fmt.Errorf("audio: %w", err)
			}
			continue
		}
		if size > maxElement {
			return Clip{}, fmt.Errorf("mkv: element of %d bytes", size)
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(br, data); err != nil {
			return Clip{}, fmt.Errorf("audio: %w", err)
		}
		switch id {
		case idInfo:
			_ = children(data, func(id int64, d []byte) error {
				if id == idTimescale && uintOf(d) > 0 {
					timescale = uintOf(d)
				}
				return nil
			})
		case idTracks:
			tracks, err := parseTracks(data)
			if err != nil {
				return Clip{}, err
			}
			for i := range tracks {
				if tracks[i].typ == 2 {
					audio = &tracks[i]
					break
				}
			}
			if audio == nil {
				return Clip{}, errors.New("audio: no audio track in Plex's stream")
			}
			if audio.codec != mp3Codec {
				if err := e.init(*audio); err != nil {
					return Clip{}, err
				}
			}
		case idTimestamp:
			cluster = uintOf(data)
		default:
			num, rel, payload, ok := block(data)
			if !ok || audio == nil || num != audio.number {
				continue
			}
			at := int((cluster + int64(rel)) * timescale / 1e6)
			if e.frames == nil && mp3Data == nil {
				e.start = at
			}
			payload, err := audio.decode(payload)
			if err != nil {
				return Clip{}, err
			}
			if audio.codec == mp3Codec {
				if mp3Data = append(mp3Data, payload...); at-e.start >= length {
					return e.mp3(mp3Data, length)
				}
				continue
			}
			e.add(payload)
			if e.ms() >= length {
				return Clip{Start: e.start, Energy: e.frames}, nil
			}
		}
	}
}

const mp3Codec = "A_MPEG/L3"

// mp3 decodes MP3 frames (16-bit stereo out) into the energy of length ms.
func (e *energy) mp3(data []byte, length int) (Clip, error) {
	d, err := mp3.NewDecoder(bytes.NewReader(data))
	if err != nil {
		return Clip{}, fmt.Errorf("audio: mp3: %w", err)
	}
	if err := e.init(mkvTrack{codec: "A_PCM/INT/LIT", rate: float64(d.SampleRate()), channels: 2, depth: 16}); err != nil {
		return Clip{}, err
	}
	pcm, err := io.ReadAll(d)
	if err != nil && len(pcm) == 0 {
		return Clip{}, fmt.Errorf("audio: mp3: %w", err)
	}
	e.add(pcm)
	if n := length / frameMS; len(e.frames) > n {
		e.frames = e.frames[:n]
	}
	return Clip{Start: e.start, Energy: e.frames}, nil
}

// floatOf reads an EBML float (4 or 8 bytes, big-endian).
func floatOf(b []byte) float64 {
	switch len(b) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b)))
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(b))
	}
	return 0
}

// energy turns PCM into the log energy of 20 ms frames, after a first-order
// high-pass that takes out the hum and most of the music's bass.
type energy struct {
	float           bool
	width, channels int
	perFrame        int // samples per frame
	start           int // ms
	prev, sum       float64
	n               int
	frames          []float64
}

func (e *energy) init(t mkvTrack) error {
	e.channels, e.width = int(max(t.channels, 1)), int(t.depth/8)
	switch {
	case t.codec == "A_PCM/INT/LIT" && (e.width == 2 || e.width == 3 || e.width == 4):
	case t.codec == "A_PCM/FLOAT/IEEE" && (e.width == 4 || e.width == 8):
		e.float = true
	default:
		return fmt.Errorf("audio: Plex sent %s (%d bit), not PCM", t.codec, t.depth)
	}
	if t.rate < 1000 {
		return fmt.Errorf("audio: sample rate %v", t.rate)
	}
	e.perFrame = int(t.rate) * frameMS / 1000
	return nil
}

func (e *energy) ms() int { return len(e.frames) * frameMS }

func (e *energy) sample(b []byte) float64 {
	switch {
	case e.float && e.width == 4:
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
	case e.float:
		return math.Float64frombits(binary.LittleEndian.Uint64(b))
	case e.width == 2:
		return float64(int16(binary.LittleEndian.Uint16(b))) / (1 << 15)
	case e.width == 3:
		return float64(int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24)) / (1 << 31)
	default:
		return float64(int32(binary.LittleEndian.Uint32(b))) / (1 << 31)
	}
}

func (e *energy) add(pcm []byte) {
	if e.frames == nil {
		e.frames = []float64{}
	}
	step := e.width * e.channels
	for i := 0; i+step <= len(pcm); i += step {
		x := 0.0
		for c := range e.channels {
			x += e.sample(pcm[i+c*e.width:])
		}
		x /= float64(e.channels)
		y := x - 0.97*e.prev
		e.prev = x
		e.sum += y * y
		if e.n++; e.n == e.perFrame {
			e.frames = append(e.frames, math.Log10(1e-10+e.sum/float64(e.n)))
			e.sum, e.n = 0, 0
		}
	}
}

// SpotResult is one clip's verdict.
type SpotResult struct {
	Start int `json:"start"` // ms
	// Shift is how late the cues are (ms) where they best follow the speech.
	Shift int `json:"shift"`
	// Weight (0 to 1) is how clearly the speech follows the cues there; 0: no verdict
	// (music, silence, or no cue in the clip).
	Weight float64 `json:"weight"`
}

// Spot finds the shift of cues that best matches the speech in c: the
// correlation of the frames' energy with "a cue is shown", over ±SpotShift.
func Spot(c Clip, cues []Cue) SpotResult {
	res := SpotResult{Start: c.Start}
	n := len(c.Energy)
	if n == 0 {
		return res
	}
	mean, sd := 0.0, 0.0
	for _, v := range c.Energy {
		mean += v
	}
	mean /= float64(n)
	for _, v := range c.Energy {
		sd += (v - mean) * (v - mean)
	}
	if sd = math.Sqrt(sd / float64(n)); sd == 0 {
		return res
	}
	// shown[j]: a cue covers the middle of frame j, from SpotShift before the clip.
	lag := SpotShift / frameMS
	shown := make([]bool, n+2*lag)
	for _, cue := range cues {
		for j := range shown {
			t := c.Start - SpotShift + j*frameMS + frameMS/2
			if t >= cue.Start && t < cue.End {
				shown[j] = true
			}
		}
	}
	best := 0.0
	for k := -lag; k <= lag; k++ {
		sum, on := 0.0, 0
		for f, v := range c.Energy {
			if shown[f+k+lag] {
				sum += (v - mean) / sd
				on++
			}
		}
		if on == 0 || on == n {
			continue
		}
		p := float64(on) / float64(n)
		if r := sum / (float64(n) * math.Sqrt(p*(1-p))); r > best || (r == best && abs(k) < abs(res.Shift/frameMS)) {
			best, res.Shift = r, k*frameMS
		}
	}
	res.Weight = min(1, max(0, (best-0.1)/0.2))
	return res
}

// Confidence is how sure the clips are that the cues are in sync, in %. The
// clips agree on a shift (their weighted median); a clip more than 400 ms
// from it is taken for noise (music or effects read as speech) and only
// lowers the agreement. The agreed shift counts fully within 400 ms (real
// subtitles in sync vary that much, seen on PMS clips), not at all past 1.2 s,
// and it takes two clear clips to reach 100 %. -1: no clip had
// a verdict.
func Confidence(rs []SpotResult) int {
	clear := slices.DeleteFunc(slices.Clone(rs), func(r SpotResult) bool { return r.Weight == 0 })
	if len(clear) == 0 {
		return -1
	}
	slices.SortFunc(clear, func(a, b SpotResult) int { return a.Shift - b.Shift })
	var total float64
	for _, r := range clear {
		total += r.Weight
	}
	median, acc := 0, 0.0
	for _, r := range clear {
		if acc += r.Weight; acc >= total/2 {
			median = r.Shift
			break
		}
	}
	var in, sum float64
	for _, r := range clear {
		if abs(r.Shift-median) <= 400 {
			in += r.Weight
			sum += r.Weight * float64(r.Shift)
		}
	}
	shift := math.Abs(sum / in)
	sync := min(1, max(0, 1-(shift-400)/800))
	return int(math.Round(100 * sync * min(1, in/2) * (0.5 + 0.5*in/total)))
}
