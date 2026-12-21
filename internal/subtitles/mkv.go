package subtitles

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// Reading the text subtitle tracks embedded in a Matroska file (#110): with
// random access (io.ReaderAt over HTTP Range) when the Cues index the track,
// otherwise in one sequential pass over the whole file.

// ErrNotIndexed is returned by ReadMKV when the file's Cues don't index the
// subtitle track: only a full read (ScanMKV) can find its blocks.
var ErrNotIndexed = errors.New("the Matroska Cues don't index this subtitle track")

// ErrNotText is returned for a track that is neither a text subtitle nor PGS.
var ErrNotText = errors.New("not a text or PGS subtitle track")

const (
	idEBML         = 0x1A45DFA3
	idSegment      = 0x18538067
	idSeekHead     = 0x114D9B74
	idSeek         = 0x4DBB
	idSeekID       = 0x53AB
	idSeekPosition = 0x53AC
	idInfo         = 0x1549A966
	idTimescale    = 0x2AD7B1
	idTracks       = 0x1654AE6B
	idTrackEntry   = 0xAE
	idTrackNumber  = 0xD7
	idTrackType    = 0x83
	idCodecID      = 0x86
	idEncodings    = 0x6D80
	idEncoding     = 0x6240
	idCompression  = 0x5034
	idCompAlgo     = 0x4254
	idCompSettings = 0x4255
	idCues         = 0x1C53BB6B
	idCuePoint     = 0xBB
	idCueTime      = 0xB3
	idCuePositions = 0xB7
	idCueTrack     = 0xF7
	idCueCluster   = 0xF1
	idCueRelative  = 0xF0
	idCueDuration  = 0xB2
	idCluster      = 0x1F43B675
	idTimestamp    = 0xE7
	idSimpleBlock  = 0xA3
	idBlockGroup   = 0xA0
	idBlock        = 0xA1
	idBlockDur     = 0x9B
	unknownSize    = -1
	maxElement     = 16 << 20 // largest element read into memory (Tracks, Cues, a subtitle block)
)

// vint reads an EBML variable-length integer; id keeps the length marker.
func vint(r io.ByteReader, id bool) (int64, error) {
	b, err := r.ReadByte()
	if err != nil {
		return 0, err
	}
	n := 1
	for mask := byte(0x80); n <= 8 && b&mask == 0; mask >>= 1 {
		n++
	}
	if n > 8 {
		return 0, errors.New("mkv: bad variable-length integer")
	}
	v := int64(b)
	if !id {
		v &= int64(0xFF >> n)
	}
	allOnes := v == int64(0xFF>>n)
	for range n - 1 {
		c, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		v = v<<8 | int64(c)
		allOnes = allOnes && c == 0xFF
	}
	if !id && allOnes {
		return unknownSize, nil
	}
	return v, nil
}

func header(r io.ByteReader) (id, size int64, err error) {
	if id, err = vint(r, true); err != nil {
		return
	}
	size, err = vint(r, false)
	return
}

// children calls fn for each child element of a master element's data.
func children(data []byte, fn func(id int64, data []byte) error) error {
	r := bytes.NewReader(data)
	for r.Len() > 0 {
		id, size, err := header(r)
		if err != nil {
			return err
		}
		if size < 0 || size > int64(r.Len()) {
			size = int64(r.Len())
		}
		start := len(data) - r.Len()
		if err := fn(id, data[start:start+int(size)]); err != nil {
			return err
		}
		_, _ = r.Seek(size, io.SeekCurrent)
	}
	return nil
}

func uintOf(b []byte) int64 {
	var v int64
	for _, c := range b {
		v = v<<8 | int64(c)
	}
	return v
}

// mkvTrack is a TrackEntry.
type mkvTrack struct {
	number int64
	typ    int64 // 17: subtitle
	codec  string
	zlib   bool
	strip  []byte // header-stripping compression: bytes removed from each block
}

func parseTracks(data []byte) ([]mkvTrack, error) {
	var out []mkvTrack
	err := children(data, func(id int64, d []byte) error {
		if id != idTrackEntry {
			return nil
		}
		var t mkvTrack
		err := children(d, func(id int64, d []byte) error {
			switch id {
			case idTrackNumber:
				t.number = uintOf(d)
			case idTrackType:
				t.typ = uintOf(d)
			case idCodecID:
				t.codec = string(bytes.TrimRight(d, "\x00"))
			case idEncodings:
				return children(d, func(id int64, d []byte) error {
					return children(d, func(id int64, d []byte) error {
						if id != idCompression {
							return nil
						}
						algo := int64(0)
						var settings []byte
						_ = children(d, func(id int64, d []byte) error {
							switch id {
							case idCompAlgo:
								algo = uintOf(d)
							case idCompSettings:
								settings = d
							}
							return nil
						})
						t.zlib, t.strip = algo == 0, nil
						if algo == 3 {
							t.strip = settings
						}
						return nil
					})
				})
			}
			return nil
		})
		out = append(out, t)
		return err
	})
	return out, err
}

// decode undoes the track's compression of a block's payload.
func (t mkvTrack) decode(payload []byte) ([]byte, error) {
	if t.zlib {
		zr, err := zlib.NewReader(bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		return io.ReadAll(io.LimitReader(zr, maxElement))
	} else if t.strip != nil {
		return append(slices.Clip(t.strip), payload...), nil
	}
	return payload, nil
}

// text returns the cue text of one block of a text subtitle track.
func (t mkvTrack) text(payload []byte) (string, error) {
	payload, err := t.decode(payload)
	if err != nil {
		return "", err
	}
	s := Decode(payload)
	switch t.codec {
	case "S_TEXT/ASS", "S_TEXT/SSA", "S_ASS", "S_SSA":
		// ReadOrder, Layer, Style, Name, MarginL, MarginR, MarginV, Effect, Text
		if f := strings.SplitN(s, ",", 9); len(f) == 9 {
			return assText(f[8]), nil
		}
		return assText(s), nil
	}
	return normText(s), nil
}

func normText(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }

func isTextCodec(codec string) bool {
	switch codec {
	case "S_TEXT/UTF8", "S_TEXT/ASCII", "S_TEXT/ASS", "S_TEXT/SSA", "S_ASS", "S_SSA", "S_TEXT/WEBVTT":
		return true
	}
	return false
}

// readable: text tracks, and PGS for its timing.
func readable(codec string) bool { return isTextCodec(codec) || codec == pgsCodec }

// block splits a (Simple)Block into its track number, relative timestamp and
// payload. Laced blocks (never used for text subtitles) are skipped.
func block(data []byte) (track int64, rel int16, payload []byte, ok bool) {
	r := bytes.NewReader(data)
	track, err := vint(r, false)
	if err != nil || r.Len() < 3 {
		return 0, 0, nil, false
	}
	rest := data[len(data)-r.Len():]
	if rest[2]&0x06 != 0 {
		return 0, 0, nil, false
	}
	return track, int16(uint16(rest[0])<<8 | uint16(rest[1])), rest[3:], true
}

// mkvScan reads Matroska elements in file order, entering Segment, Cluster
// and BlockGroup and skipping the rest, and collects the text subtitle cues.
type mkvScan struct {
	r         *bufio.Reader
	timescale int64 // ns per tick
	tracks    []mkvTrack
	cluster   int64
	cues      map[int64][]Cue // track number -> cues
	pgs       map[int64][]pgsEvent
	pending   *pendingCue
	progress  func(n int64)
	read      int64
}

type pendingCue struct {
	track      int64
	start, dur int64 // ticks
	text       string
}

func (s *mkvScan) ReadByte() (byte, error) {
	b, err := s.r.ReadByte()
	if err == nil {
		s.read++
	}
	return b, err
}

func (s *mkvScan) readN(n int64) ([]byte, error) {
	if n > maxElement {
		return nil, fmt.Errorf("mkv: element of %d bytes", n)
	}
	b := make([]byte, n)
	_, err := io.ReadFull(s.r, b)
	s.read += int64(len(b))
	return b, err
}

func (s *mkvScan) skip(n int64) error {
	m, err := s.r.Discard(int(n))
	s.read += int64(m)
	if s.progress != nil {
		s.progress(s.read)
	}
	return err
}

func (s *mkvScan) track(number int64) (mkvTrack, bool) {
	i := slices.IndexFunc(s.tracks, func(t mkvTrack) bool { return t.number == number })
	if i < 0 || !readable(s.tracks[i].codec) {
		return mkvTrack{}, false
	}
	return s.tracks[i], true
}

func (s *mkvScan) flush() {
	p := s.pending
	s.pending = nil
	if p == nil || p.text == "" {
		return
	}
	dur := p.dur
	if dur <= 0 {
		dur = 3_000_000_000 / s.timescale // no BlockDuration: 3 s
	}
	start, end := int(p.start*s.timescale/1e6), int((p.start+dur)*s.timescale/1e6)
	if start >= 0 && end <= MaxTime {
		s.cues[p.track] = append(s.cues[p.track], Cue{Start: start, End: end, Text: p.text})
	}
}

func (s *mkvScan) onBlock(data []byte) {
	s.flush()
	num, rel, payload, ok := block(data)
	if !ok {
		return
	}
	t, ok := s.track(num)
	if !ok {
		return
	}
	if t.codec == pgsCodec {
		if payload, err := t.decode(payload); err == nil {
			if show, ok := pgsShows(payload); ok {
				s.pgs[num] = append(s.pgs[num], pgsEvent{at: int((s.cluster + int64(rel)) * s.timescale / 1e6), show: show})
			}
		}
		return
	}
	if text, err := t.text(payload); err == nil {
		s.pending = &pendingCue{track: num, start: s.cluster + int64(rel), text: text}
	}
}

func (s *mkvScan) run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		id, size, err := header(s)
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			s.flush()
			return nil
		} else if err != nil {
			return err
		}
		switch id {
		case idSegment, idCluster, idBlockGroup:
			if id == idCluster {
				s.flush()
			}
			continue // enter: its children follow
		}
		if size < 0 {
			return fmt.Errorf("mkv: element %x of unknown size", id)
		}
		switch id {
		case idInfo, idTracks, idTimestamp, idBlockDur, idSimpleBlock, idBlock:
		default:
			if err := s.skip(size); err != nil {
				s.flush()
				return nil // a truncated file still gives its cues
			}
			continue
		}
		if (id == idSimpleBlock || id == idBlock) && size > 64<<10 {
			// Big blocks are video or audio: look at the track number only.
			head, err := s.r.Peek(8)
			if err != nil && len(head) == 0 {
				return err
			}
			if num, _, _, ok := block(head); !ok || !s.isText(num) {
				s.flush()
				if err := s.skip(size); err != nil {
					return nil
				}
				continue
			}
		}
		data, err := s.readN(size)
		if err != nil {
			s.flush()
			return nil
		}
		switch id {
		case idInfo:
			_ = children(data, func(id int64, d []byte) error {
				if id == idTimescale && uintOf(d) > 0 {
					s.timescale = uintOf(d)
				}
				return nil
			})
		case idTracks:
			if s.tracks, err = parseTracks(data); err != nil {
				return err
			}
		case idTimestamp:
			s.flush()
			s.cluster = uintOf(data)
		case idBlockDur:
			if s.pending != nil {
				s.pending.dur = uintOf(data)
			}
		default:
			s.onBlock(data)
		}
	}
}

func (s *mkvScan) isText(num int64) bool {
	_, ok := s.track(num)
	return ok
}

func newScan(r io.Reader, progress func(int64)) *mkvScan {
	return &mkvScan{r: bufio.NewReaderSize(r, 256<<10), timescale: 1_000_000, cues: map[int64][]Cue{}, pgs: map[int64][]pgsEvent{}, progress: progress}
}

// ScanMKV reads a whole Matroska file in order and returns the cues of each
// of its text and PGS (timing only) subtitle tracks, by track position (0-based, the order of the
// TrackEntry elements, as ffprobe numbers streams). progress, if set, is
// called with the bytes read so far.
func ScanMKV(ctx context.Context, r io.Reader, progress func(n int64)) (map[int][]Cue, error) {
	s := newScan(r, progress)
	if err := s.run(ctx); err != nil {
		return nil, err
	}
	out := map[int][]Cue{}
	for i, t := range s.tracks {
		switch {
		case isTextCodec(t.codec):
			out[i] = sortCues(s.cues[t.number])
		case t.codec == pgsCodec:
			out[i] = pgsCues(s.pgs[t.number])
		}
	}
	if len(s.tracks) == 0 {
		return nil, errors.New("mkv: no Tracks element")
	}
	return out, nil
}

func sortCues(c []Cue) []Cue {
	if c == nil {
		c = []Cue{}
	}
	slices.SortStableFunc(c, func(a, b Cue) int { return a.Start - b.Start })
	return c
}

// readerAtByte reads one element header at an offset of an io.ReaderAt.
func headerAt(r io.ReaderAt, off int64) (id, size int64, n int, err error) {
	b := make([]byte, 16)
	m, err := r.ReadAt(b, off)
	if m == 0 {
		return 0, 0, 0, err
	}
	br := bytes.NewReader(b[:m])
	id, size, err = header(br)
	return id, size, m - br.Len(), err
}

func elementAt(r io.ReaderAt, off int64) (id int64, data []byte, err error) {
	id, size, n, err := headerAt(r, off)
	if err != nil {
		return 0, nil, err
	}
	if size < 0 || size > maxElement {
		return 0, nil, fmt.Errorf("mkv: element %x at %d has size %d", id, off, size)
	}
	data = make([]byte, size)
	if _, err := r.ReadAt(data, off+int64(n)); err != nil && !errors.Is(err, io.EOF) {
		return 0, nil, err
	}
	return id, data, nil
}

// ReadMKV reads the text (or PGS, timing only) subtitle track at position index (0-based, in
// TrackEntry order) of a Matroska file with random access: the Tracks, the
// Cues, then each indexed block. It returns ErrNotIndexed when the Cues
// don't list the track, and ErrNotText when it is neither.
// mkvIndex locates a track's indexed blocks in a Matroska file.
type mkvIndex struct {
	seg       int64 // the Segment's data offset
	track     mkvTrack
	timescale int64
	entries   []cueEntry
}

// indexMKV reads the Tracks and the Cues of a Matroska file for the track at
// position index, with random access.
func indexMKV(r io.ReaderAt, index int) (mkvIndex, error) {
	id, size, n, err := headerAt(r, 0)
	if err != nil || id != idEBML {
		return mkvIndex{}, errors.New("mkv: not a Matroska file")
	}
	seg := size + int64(n)
	if id, _, n, err = headerAt(r, seg); err != nil || id != idSegment {
		return mkvIndex{}, errors.New("mkv: no Segment")
	}
	seg += int64(n) // Seek and Cue positions are relative to the Segment's data
	pos := map[int64]int64{}
	// The SeekHead (or the top-level elements before the first Cluster) locate Info, Tracks and Cues.
	for off, i := seg, 0; i < 64; i++ {
		id, size, n, err := headerAt(r, off)
		if err != nil || id == idCluster || size < 0 {
			break
		}
		if _, ok := pos[id]; !ok {
			pos[id] = off - seg
		}
		if id == idSeekHead {
			if _, data, err := elementAt(r, off); err == nil {
				_ = children(data, func(id int64, d []byte) error {
					var sid, sp int64 = 0, -1
					_ = children(d, func(id int64, d []byte) error {
						switch id {
						case idSeekID:
							sid = uintOf(d)
						case idSeekPosition:
							sp = uintOf(d)
						}
						return nil
					})
					if _, ok := pos[sid]; !ok && sp >= 0 {
						pos[sid] = sp
					}
					return nil
				})
			}
		}
		off += int64(n) + size
	}
	s := newScan(nil, nil)
	if p, ok := pos[idInfo]; ok {
		if _, data, err := elementAt(r, seg+p); err == nil {
			_ = children(data, func(id int64, d []byte) error {
				if id == idTimescale && uintOf(d) > 0 {
					s.timescale = uintOf(d)
				}
				return nil
			})
		}
	}
	p, ok := pos[idTracks]
	if !ok {
		return mkvIndex{}, errors.New("mkv: no Tracks element")
	}
	_, data, err := elementAt(r, seg+p)
	if err != nil {
		return mkvIndex{}, err
	}
	if s.tracks, err = parseTracks(data); err != nil {
		return mkvIndex{}, err
	}
	if index < 0 || index >= len(s.tracks) || !readable(s.tracks[index].codec) {
		return mkvIndex{}, ErrNotText
	}
	t := s.tracks[index]
	p, ok = pos[idCues]
	if !ok {
		return mkvIndex{}, ErrNotIndexed
	}
	if _, data, err = elementAt(r, seg+p); err != nil {
		return mkvIndex{}, err
	}
	var entries []cueEntry
	_ = children(data, func(id int64, d []byte) error {
		if id != idCuePoint {
			return nil
		}
		var time int64
		return children(d, func(id int64, d []byte) error {
			switch id {
			case idCueTime:
				time = uintOf(d)
			case idCuePositions:
				e := cueEntry{time: time, rel: -1}
				var track int64
				_ = children(d, func(id int64, d []byte) error {
					switch id {
					case idCueTrack:
						track = uintOf(d)
					case idCueCluster:
						e.cluster = uintOf(d)
					case idCueRelative:
						e.rel = uintOf(d)
					case idCueDuration:
						e.dur = uintOf(d)
					}
					return nil
				})
				if track == t.number {
					entries = append(entries, e)
				}
			}
			return nil
		})
	})
	if len(entries) == 0 {
		return mkvIndex{}, ErrNotIndexed
	}
	return mkvIndex{seg, t, s.timescale, entries}, nil
}

func ReadMKV(ctx context.Context, r io.ReaderAt, index int) ([]Cue, error) {
	x, err := indexMKV(r, index)
	if err != nil {
		return nil, err
	}
	seg, t, entries := x.seg, x.track, x.entries
	s := mkvScan{timescale: x.timescale}
	if t.codec == pgsCodec {
		return readPGS(ctx, r, seg, t, s.timescale, entries)
	}
	// Each indexed block is a small read; a few at a time, as Plex serves ranges quickly.
	var (
		mu       sync.Mutex
		firstErr error
		wg       sync.WaitGroup
		sem      = make(chan struct{}, 8)
		clusters = map[int64]bool{}
		hint     atomic.Int64 // the size of a Cluster's header, once seen
	)
	cues := []Cue{}
	add := func(c []Cue, err error) {
		mu.Lock()
		defer mu.Unlock()
		cues = append(cues, c...)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, e := range entries {
		if e.rel < 0 { // no relative position: read the whole cluster, once
			if clusters[e.cluster] {
				continue
			}
			clusters[e.cluster] = true
		}
		if ctx.Err() != nil {
			break
		}
		// The first exact read learns the Cluster header's size before the
		// others start, so they each cost one request.
		if _, exact := r.(RangeReader); exact && e.rel >= 0 && hint.Load() == 0 {
			add(readIndexed(r, &hint, seg, t, s.timescale, e.time, e.cluster, e.rel, e.dur))
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			add(readIndexed(r, &hint, seg, t, s.timescale, e.time, e.cluster, e.rel, e.dur))
		}()
	}
	wg.Wait()
	if err := cmpErr(ctx.Err(), firstErr); err != nil {
		return nil, err
	}
	return dedupe(sortCues(cues)), nil
}

// cueEntry is one CuePosition of the track read.
type cueEntry struct{ time, cluster, rel, dur int64 }

func cmpErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func readIndexed(r io.ReaderAt, hint *atomic.Int64, seg int64, t mkvTrack, timescale, time, cluster, rel, dur int64) ([]Cue, error) {
	if rel < 0 {
		id, data, err := elementAt(r, seg+cluster)
		if err != nil || id != idCluster {
			return nil, cmpErr(err, errors.New("mkv: Cue doesn't point at a Cluster"))
		}
		s := newScan(bytes.NewReader(data), nil)
		s.timescale, s.tracks = timescale, []mkvTrack{t}
		if err := s.run(context.Background()); err != nil {
			return nil, err
		}
		return s.cues[t.number], nil
	}
	// CueRelativePosition counts from the Cluster's data, after its header.
	// A reader of exact ranges (Plex) skips the header read: the block is
	// fetched where the last header size says it is, and checked (#243).
	rr, exact := r.(RangeReader)
	if h := hint.Load(); exact && h > 0 {
		if cues, ok := readBlockGuess(rr, seg+cluster+h+rel, t, timescale, time, dur); ok {
			return cues, nil
		}
	}
	cid, _, n, err := headerAt(r, seg+cluster)
	if err != nil || cid != idCluster {
		return nil, cmpErr(err, errors.New("mkv: Cue doesn't point at a Cluster"))
	}
	hint.Store(int64(n))
	id, data, err := elementAt(r, seg+cluster+int64(n)+rel)
	if err != nil {
		return nil, err
	}
	return blockCues(id, data, t, timescale, time, dur)
}

// RangeReader is an io.ReaderAt that also reads exactly the bytes asked for,
// with no read-ahead: one small request for one small block.
type RangeReader interface {
	ReadRangeAt(p []byte, off int64) (int, error)
}

// blockWindow is what the first read of a block fetches: most subtitle
// blocks are far smaller.
const blockWindow = 512

// readBlockGuess reads the block expected at off in one request. ok is false
// when what is there is not a block of the track (the guess of the cluster
// header size was wrong): the caller then reads the header.
func readBlockGuess(r RangeReader, off int64, t mkvTrack, timescale, time, dur int64) ([]Cue, bool) {
	win := make([]byte, blockWindow)
	m, err := r.ReadRangeAt(win, off)
	if m == 0 || (err != nil && !errors.Is(err, io.EOF)) {
		return nil, false
	}
	win = win[:m]
	br := bytes.NewReader(win)
	id, size, err := header(br)
	if err != nil || (id != idSimpleBlock && id != idBlockGroup) || size <= 0 || size > 1<<20 {
		return nil, false
	}
	hdr := m - br.Len()
	data := win[hdr:]
	if int64(len(data)) >= size {
		data = data[:size]
	} else {
		data = make([]byte, size)
		if n, err := r.ReadRangeAt(data, off+int64(hdr)); err != nil && !errors.Is(err, io.EOF) || int64(n) != size {
			return nil, false
		}
	}
	cues, err := blockCues(id, data, t, timescale, time, dur)
	if err != nil || len(cues) == 0 {
		return nil, false
	}
	return cues, true
}

// blockCues turns the data of one SimpleBlock or BlockGroup into the track's cues.
func blockCues(id int64, data []byte, t mkvTrack, timescale, time, dur int64) ([]Cue, error) {
	s := newScan(nil, nil)
	s.timescale, s.tracks = timescale, []mkvTrack{t}
	switch id {
	case idSimpleBlock:
		s.onBlock(data)
	case idBlockGroup:
		_ = children(data, func(id int64, d []byte) error {
			switch id {
			case idBlock:
				s.onBlock(d)
			case idBlockDur:
				if s.pending != nil {
					s.pending.dur = uintOf(d)
				}
			}
			return nil
		})
	default:
		return nil, fmt.Errorf("mkv: Cue points at element %x, not a block", id)
	}
	if s.pending != nil {
		s.pending.start = time // CueTime is the block's absolute timestamp
		if s.pending.dur == 0 {
			s.pending.dur = dur
		}
	}
	s.flush()
	return s.cues[t.number], nil
}

// dedupe drops cues repeated by several Cue points for one block.
func dedupe(c []Cue) []Cue {
	return slices.CompactFunc(c, func(a, b Cue) bool { return a == b })
}
