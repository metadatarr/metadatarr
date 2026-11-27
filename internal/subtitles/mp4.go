package subtitles

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"unicode/utf16"
)

// Reading a tx3g (mov_text) subtitle track embedded in an MP4/MOV file (#110):
// the moov box's sample tables give each sample's offset, size and time, so
// only moov and the subtitle samples are read.

type box struct {
	typ        string
	off, start int64 // box offset, data offset
	end        int64
}

// boxes lists the boxes between off and end.
func boxes(r io.ReaderAt, off, end int64) ([]box, error) {
	var out []box
	h := make([]byte, 16)
	for off+8 <= end {
		if n, err := r.ReadAt(h, off); n < 8 {
			return out, cmpErr(err, io.ErrUnexpectedEOF)
		}
		size, hl := int64(binary.BigEndian.Uint32(h)), int64(8)
		switch size {
		case 1:
			size, hl = int64(binary.BigEndian.Uint64(h[8:])), 16
		case 0:
			size = end - off
		}
		if size < hl || off+size > end {
			return out, fmt.Errorf("mp4: bad box size at %d", off)
		}
		out = append(out, box{typ: string(h[4:8]), off: off, start: off + hl, end: off + size})
		off += size
	}
	return out, nil
}

func child(r io.ReaderAt, b box, typ string) (box, error) {
	list, err := boxes(r, b.start, b.end)
	for _, c := range list {
		if c.typ == typ {
			return c, nil
		}
	}
	return box{}, cmpErr(err, fmt.Errorf("mp4: no %s box", typ))
}

func path(r io.ReaderAt, b box, types ...string) (box, error) {
	var err error
	for _, t := range types {
		if b, err = child(r, b, t); err != nil {
			return b, err
		}
	}
	return b, nil
}

func data(r io.ReaderAt, b box) ([]byte, error) {
	if b.end-b.start > maxElement {
		return nil, fmt.Errorf("mp4: %s box of %d bytes", b.typ, b.end-b.start)
	}
	d := make([]byte, b.end-b.start)
	_, err := r.ReadAt(d, b.start)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return d, err
}

// fullBox returns a full box's data after its version and flags, and the version.
func fullBox(r io.ReaderAt, b box) ([]byte, byte, error) {
	d, err := data(r, b)
	if err != nil || len(d) < 4 {
		return nil, 0, cmpErr(err, errors.New("mp4: short box"))
	}
	return d[4:], d[0], nil
}

// table reads a full box that is a count followed by entries of width bytes.
func table(r io.ReaderAt, b box, width int) ([]byte, error) {
	d, _, err := fullBox(r, b)
	if err != nil {
		return nil, err
	}
	if len(d) < 4 {
		return nil, errors.New("mp4: short table")
	}
	n := int(binary.BigEndian.Uint32(d))
	if b.typ == "stsz" { // sample size, count, then sizes if the sample size is 0
		if len(d) < 8 {
			return nil, errors.New("mp4: short stsz")
		}
		return d, nil
	}
	d = d[4:]
	if n*width > len(d) {
		return nil, fmt.Errorf("mp4: %s lists %d entries", b.typ, n)
	}
	return d[:n*width], nil
}

// ReadMP4 reads the tx3g text subtitle track at position index (0-based, in
// trak order, as ffprobe numbers streams) of an MP4/MOV file of the given size.
func ReadMP4(ctx context.Context, r io.ReaderAt, size int64, index int) ([]Cue, error) {
	top, err := boxes(r, 0, size)
	var moov box
	for _, b := range top {
		if b.typ == "moov" {
			moov = b
		}
	}
	if moov.typ == "" {
		return nil, cmpErr(err, errors.New("mp4: no moov box"))
	}
	list, err := boxes(r, moov.start, moov.end)
	if err != nil {
		return nil, err
	}
	var trak box
	for _, b := range list {
		if b.typ == "trak" {
			if index == 0 {
				trak = b
				break
			}
			index--
		}
	}
	if trak.typ == "" {
		return nil, ErrNotText
	}
	mdia, err := child(r, trak, "mdia")
	if err != nil {
		return nil, err
	}
	stbl, err := path(r, mdia, "minf", "stbl")
	if err != nil {
		return nil, err
	}
	stsd, err := child(r, stbl, "stsd")
	if err != nil {
		return nil, err
	}
	if d, _, err := fullBox(r, stsd); err != nil || len(d) < 12 || string(d[8:12]) != "tx3g" {
		return nil, ErrNotText
	}
	var timescale int64
	if b, err := child(r, mdia, "mdhd"); err != nil {
		return nil, err
	} else if d, v, err := fullBox(r, b); err != nil {
		return nil, err
	} else if v == 1 && len(d) >= 20 {
		timescale = int64(binary.BigEndian.Uint32(d[16:]))
	} else if len(d) >= 12 {
		timescale = int64(binary.BigEndian.Uint32(d[8:]))
	}
	if timescale <= 0 {
		return nil, errors.New("mp4: no timescale")
	}
	tab := func(typ string, width int) ([]byte, error) {
		b, err := child(r, stbl, typ)
		if err != nil {
			return nil, err
		}
		return table(r, b, width)
	}
	stts, err := tab("stts", 8)
	if err != nil {
		return nil, err
	}
	stsc, err := tab("stsc", 12)
	if err != nil {
		return nil, err
	}
	stsz, err := tab("stsz", 4)
	if err != nil {
		return nil, err
	}
	var chunks []int64
	if co, err := tab("stco", 4); err == nil {
		for i := 0; i < len(co); i += 4 {
			chunks = append(chunks, int64(binary.BigEndian.Uint32(co[i:])))
		}
	} else if co, err := tab("co64", 8); err == nil {
		for i := 0; i < len(co); i += 8 {
			chunks = append(chunks, int64(binary.BigEndian.Uint64(co[i:])))
		}
	} else {
		return nil, err
	}

	// One sample per cue: its time from stts, its size from stsz, its offset from stsc + stco.
	fixed, count := int64(binary.BigEndian.Uint32(stsz)), int(binary.BigEndian.Uint32(stsz[4:]))
	if count > 200000 || (fixed == 0 && len(stsz) < 8+4*count) {
		return nil, errors.New("mp4: bad stsz")
	}
	type sample struct{ off, size, start, end int64 }
	samples := make([]sample, 0, count)
	var t int64
	for i := 0; i+8 <= len(stts) && len(samples) < count; i += 8 {
		n, d := int(binary.BigEndian.Uint32(stts[i:])), int64(binary.BigEndian.Uint32(stts[i+4:]))
		for ; n > 0 && len(samples) < count; n-- {
			s := sample{start: t, end: t + d, size: fixed}
			if fixed == 0 {
				s.size = int64(binary.BigEndian.Uint32(stsz[8+4*len(samples):]))
			}
			samples = append(samples, s)
			t += d
		}
	}
	si := 0
	for e := 0; e+12 <= len(stsc); e += 12 {
		first, per := int(binary.BigEndian.Uint32(stsc[e:])), int(binary.BigEndian.Uint32(stsc[e+4:]))
		last := len(chunks)
		if e+24 <= len(stsc) {
			last = int(binary.BigEndian.Uint32(stsc[e+12:])) - 1
		}
		for c := first - 1; c < last && c >= 0 && c < len(chunks); c++ {
			off := chunks[c]
			for k := 0; k < per && si < len(samples); k++ {
				samples[si].off = off
				off += samples[si].size
				si++
			}
		}
	}

	cues := make([]Cue, len(samples))
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		sem      = make(chan struct{}, 8)
	)
	for i, s := range samples {
		if s.size <= 2 || s.size > 64<<10 || ctx.Err() != nil {
			continue // 2 bytes: an empty sample, the gap between two cues
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			b := make([]byte, s.size)
			if _, err := r.ReadAt(b, s.off); err != nil && !errors.Is(err, io.EOF) {
				mu.Lock()
				firstErr = cmpErr(firstErr, err)
				mu.Unlock()
				return
			}
			cues[i] = Cue{Start: int(s.start * 1000 / timescale), End: int(s.end * 1000 / timescale), Text: tx3gText(b)}
		}()
	}
	wg.Wait()
	if err := cmpErr(ctx.Err(), firstErr); err != nil {
		return nil, err
	}
	out := []Cue{}
	for _, c := range cues {
		if c.Text != "" && c.End <= MaxTime {
			out = append(out, c)
		}
	}
	return sortCues(out), nil
}

// tx3gText is a tx3g sample's text: a 16-bit length, then UTF-8 or UTF-16
// (with a BOM) text, then style boxes.
func tx3gText(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	n := int(binary.BigEndian.Uint16(b))
	b = b[2:]
	if n > len(b) {
		n = len(b)
	}
	b = b[:n]
	if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
		u := make([]uint16, (len(b)-2)/2)
		for i := range u {
			u[i] = binary.BigEndian.Uint16(b[2+2*i:])
		}
		return normText(string(utf16.Decode(u)))
	}
	return normText(Decode(b))
}
