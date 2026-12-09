package subtitles

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"testing"
)

// pcmMKV is a Matroska stream as Plex's transcoder sends it: a video track
// (one big block) and 16 kHz mono PCM in a Cluster of unknown size, from at
// (ms): first 1 s of near silence, then 1 s of a 1 kHz tone.
func pcmMKV(at uint64) []byte {
	audio := ebml(idAudio, ebml(idSampling, binary.BigEndian.AppendUint32(nil, math.Float32bits(16000))),
		ebmlUint(idChannels, 1), ebmlUint(idBitDepth, 16))
	tracks := ebml(idTracks,
		ebml(idTrackEntry, ebmlUint(idTrackNumber, 1), ebmlUint(idTrackType, 1), ebml(idCodecID, []byte("V_MPEG4/ISO/AVC"))),
		ebml(idTrackEntry, ebmlUint(idTrackNumber, 2), ebmlUint(idTrackType, 2), ebml(idCodecID, []byte("A_PCM/INT/LIT")), audio))
	body := [][]byte{ebmlUint(idTimestamp, at), ebml(idSimpleBlock, []byte{0x81, 0, 0, 0x80}, make([]byte, 100<<10))}
	for b := range 20 { // 100 ms blocks
		pcm := make([]byte, 0, 3200)
		for i := range 1600 {
			x := 0.001 * math.Sin(float64(i))
			if b >= 10 {
				x = 0.5 * math.Sin(2*math.Pi*1000*float64(b*1600+i)/16000)
			}
			pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(x*32767)))
		}
		rel := int16(b * 100)
		body = append(body, ebml(idSimpleBlock, []byte{0x82, byte(rel >> 8), byte(rel), 0x80}, pcm))
	}
	cluster := append([]byte{0x1F, 0x43, 0xB6, 0x75, 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, bytes.Join(body, nil)...)
	return append(ebml(idEBML), ebml(idSegment, tracks, cluster)...)
}

func TestReadAudio(t *testing.T) {
	t.Parallel()
	c, err := ReadAudio(context.Background(), bytes.NewReader(pcmMKV(61_000)), 2000)
	if err != nil {
		t.Fatal(err)
	}
	if c.Start != 61_000 || len(c.Energy) != 100 {
		t.Fatalf("start %d, %d frames; want 61000, 100", c.Start, len(c.Energy))
	}
	if c.Energy[75]-c.Energy[25] < 3 {
		t.Errorf("tone %.1f vs silence %.1f: want the tone well above", c.Energy[75], c.Energy[25])
	}
	if _, err := ReadAudio(context.Background(), bytes.NewReader(pcmMKV(0)), 5000); err == nil {
		t.Error("a stream shorter than asked: want an error")
	}
}

// audio_clip.mkv is what Plex's transcoder sends, made with ffmpeg: MP3
// (44.1 kHz mono) in Matroska from 61 s, 1 s of silence then a 1 kHz tone.
func TestReadAudioMP3(t *testing.T) {
	t.Parallel()
	c, err := ReadAudio(context.Background(), bytes.NewReader(fixture(t, "audio_clip.mkv")), 2000)
	if err != nil {
		t.Fatal(err)
	}
	if c.Start != 61_000 || len(c.Energy) != 100 {
		t.Fatalf("start %d, %d frames; want 61000, 100", c.Start, len(c.Energy))
	}
	if c.Energy[75]-c.Energy[25] < 3 {
		t.Errorf("tone %.1f vs silence %.1f: want the tone well above", c.Energy[75], c.Energy[25])
	}
}

// speech is a clip of 30 s from start with speech in random turns, and its cues shifted by shift ms.
func speech(rnd *rand.Rand, start, shift int) (Clip, []Cue) {
	c := Clip{Start: start}
	var cues []Cue
	for t := start - SpotShift; t < start+SpotLength+SpotShift; {
		talk, pause := 800+rnd.IntN(2500), 300+rnd.IntN(1500)
		cues = append(cues, Cue{Start: t + shift, End: t + talk + shift})
		t += talk + pause
	}
	for f := range SpotLength / frameMS {
		t, v := start+f*frameMS+frameMS/2, -4.0
		for _, q := range cues {
			if t >= q.Start-shift && t < q.End-shift {
				v = -1.5
			}
		}
		c.Energy = append(c.Energy, v+rnd.NormFloat64()*0.6)
	}
	return c, cues
}

func TestSpot(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(1, 2))
	for _, shift := range []int{0, 300, -700, 1500} {
		c, cues := speech(rnd, 600_000, shift)
		r := Spot(c, cues)
		if abs(r.Shift-shift) > 60 || r.Weight < 0.9 {
			t.Errorf("cues %d ms late: got shift %d, weight %.2f", shift, r.Shift, r.Weight)
		}
	}
	// Music: energy that has nothing to do with the cues.
	c, cues := speech(rnd, 600_000, 0)
	for i := range c.Energy {
		c.Energy[i] = rnd.NormFloat64()
	}
	if r := Spot(c, cues); r.Weight > 0.3 {
		t.Errorf("unrelated audio: weight %.2f, want low", r.Weight)
	}
	if r := Spot(Clip{Energy: make([]float64, 100)}, cues); r.Weight != 0 {
		t.Errorf("flat audio: weight %.2f, want 0", r.Weight)
	}
}

func TestConfidence(t *testing.T) {
	t.Parallel()
	clear := func(shifts ...int) []SpotResult {
		var rs []SpotResult
		for _, s := range shifts {
			rs = append(rs, SpotResult{Shift: s, Weight: 1})
		}
		return rs
	}
	for _, tc := range []struct {
		name string
		rs   []SpotResult
		want int
	}{
		{"in sync", clear(0, 40, -120, 200), 100},
		{"late by 1.2 s", clear(1200, 1180, 1220, 1200), 0},
		{"one clip of four is noise", clear(0, 0, 0, 1500), 88},
		{"one clip of eight is noise", clear(-60, -60, -100, 0, -80, -120, -20, -740), 94},
		{"0.8 s late", clear(800, 800), 50},
		{"0.3 s late", clear(300, 280, 320), 100},
		{"one clear clip", clear(0), 50},
		{"split: half late", clear(0, 0, 1200, 1200), 75},
		{"no verdict", []SpotResult{{Shift: 0}, {Shift: 900}}, -1},
	} {
		if got := Confidence(tc.rs); got != tc.want {
			t.Errorf("%s: %d %%, want %d", tc.name, got, tc.want)
		}
	}
}

func TestSpotOffsets(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(3, 4))
	const film = 100 * 60_000
	got := SpotOffsets(film, rnd)
	if len(got) != SpotClips {
		t.Fatalf("%d clips, want %d", len(got), SpotClips)
	}
	for i, o := range got {
		lo := film/10 + i*film*8/10/SpotClips
		if o < lo || o+SpotLength > lo+film*8/10/SpotClips {
			t.Errorf("clip %d at %d: outside its part", i, o)
		}
	}
	if n := len(SpotOffsets(3*60_000, rnd)); n != 4 {
		t.Errorf("a 3-minute item: %d clips, want 4", n)
	}
	if SpotOffsets(60_000, rnd) != nil {
		t.Error("a 1-minute item: want no clip")
	}
}
