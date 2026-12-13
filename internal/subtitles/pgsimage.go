package subtitles

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"slices"
	"sync"
)

// Decoding a PGS display set into a picture (#104), so that a vision model
// can read its text. A display set is a run of segments, each a type (1
// byte), a size (2) and its data: the composition (PCS) places objects on
// the screen, the palette (PDS) gives YCbCr and alpha per colour index, and
// each object (ODS, possibly split over several segments) is a run-length
// coded bitmap of colour indexes.

const (
	segPDS = 0x14
	segODS = 0x15
	segPCS = 0x16
	segEND = 0x80

	maxPGSSide = 4096 // a Blu-ray caption is at most 1920 wide
)

var errPGSImage = errors.New("pgs: display set has no picture")

type pgsObject struct {
	w, h int
	data []byte // RLE, every fragment joined
}

type pgsPlacement struct {
	id   uint16
	x, y int
}

// pgsEntry is a palette entry: YCbCr and alpha.
type pgsEntry struct{ y, cr, cb, a uint8 }

// pgsDecoded is a display set's placed objects, their palette and the box
// they cover.
type pgsDecoded struct {
	placed  []pgsPlacement
	palette [256]pgsEntry
	objects map[uint16]*pgsObject
	box     image.Rectangle
}

// draw walks every pixel of the placed objects, relative to the box.
func (d *pgsDecoded) draw(set func(x, y int, e pgsEntry)) {
	for _, pl := range d.placed {
		o := d.objects[pl.id]
		if o == nil {
			continue
		}
		ox, oy := pl.x-d.box.Min.X, pl.y-d.box.Min.Y
		pgsRLE(o, func(x, y int, c uint8) {
			if e := d.palette[c]; e.a != 0 {
				set(ox+x, oy+y, e)
			}
		})
	}
}

// PGSImage decodes a display set into a grayscale picture of its captions,
// dark text on white, cropped to the objects it shows. It answers
// errPGSImage for a set that clears the screen or carries no object.
func PGSImage(payload []byte) (*image.Gray, error) {
	d, err := decodePGS(payload)
	if err != nil {
		return nil, err
	}
	img := image.NewGray(image.Rect(0, 0, d.box.Dx(), d.box.Dy()))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	d.draw(func(x, y int, e pgsEntry) {
		// Light text with a dark outline, on nothing: the pixel's
		// brightness over black, inverted to dark text on white.
		v := uint16(e.y) * uint16(e.a) / 255
		img.SetGray(x, y, color.Gray{Y: 255 - uint8(v)})
	})
	return img, nil
}

// PGSPicture decodes a display set into its captions as the film shows
// them (#170): their own colours on a transparent background, cropped to
// the objects. It answers errPGSImage as PGSImage does.
func PGSPicture(payload []byte) (*image.NRGBA, error) {
	d, err := decodePGS(payload)
	if err != nil {
		return nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, d.box.Dx(), d.box.Dy()))
	d.draw(func(x, y int, e pgsEntry) {
		r, g, b := color.YCbCrToRGB(e.y, e.cb, e.cr)
		img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: e.a})
	})
	return img, nil
}

func decodePGS(payload []byte) (*pgsDecoded, error) {
	var (
		placed  []pgsPlacement
		palette [256]pgsEntry
		objects = map[uint16]*pgsObject{}
	)
	for len(payload) >= 3 {
		typ, size := payload[0], int(binary.BigEndian.Uint16(payload[1:3]))
		if len(payload) < 3+size {
			return nil, errors.New("pgs: truncated segment")
		}
		d := payload[3 : 3+size]
		payload = payload[3+size:]
		switch typ {
		case segPCS:
			// width, height (2+2), frame rate (1), number (2), state (1),
			// palette update and id (1+1), object count (1), then per object:
			// id (2), window (1), crop flag (1), x, y (2+2), crop (8 if flagged).
			if len(d) < 11 {
				return nil, errors.New("pgs: short composition")
			}
			n, p := int(d[10]), d[11:]
			for range n {
				if len(p) < 8 {
					return nil, errors.New("pgs: short composition object")
				}
				placed = append(placed, pgsPlacement{binary.BigEndian.Uint16(p), int(binary.BigEndian.Uint16(p[4:])), int(binary.BigEndian.Uint16(p[6:]))})
				if p[3]&0x80 != 0 {
					p = p[min(len(p), 16):]
				} else {
					p = p[8:]
				}
			}
		case segPDS:
			for p := d[min(len(d), 2):]; len(p) >= 5; p = p[5:] {
				palette[p[0]] = pgsEntry{y: p[1], cr: p[2], cb: p[3], a: p[4]}
			}
		case segODS:
			// id (2), version (1), sequence flags (1: 0x80 first, 0x40 last),
			// then in the first fragment: data length (3), width, height (2+2).
			if len(d) < 4 {
				return nil, errors.New("pgs: short object")
			}
			id := binary.BigEndian.Uint16(d)
			if d[3]&0x80 != 0 {
				if len(d) < 11 {
					return nil, errors.New("pgs: short object")
				}
				w, h := int(binary.BigEndian.Uint16(d[7:])), int(binary.BigEndian.Uint16(d[9:]))
				if w <= 0 || h <= 0 || w > maxPGSSide || h > maxPGSSide {
					return nil, errors.New("pgs: object size out of range")
				}
				objects[id] = &pgsObject{w: w, h: h, data: append([]byte(nil), d[11:]...)}
			} else if o := objects[id]; o != nil {
				o.data = append(o.data, d[4:]...)
			}
		case segEND:
			payload = nil
		}
	}
	// The picture covers every placed object.
	var box image.Rectangle
	for _, pl := range placed {
		if o := objects[pl.id]; o != nil {
			box = box.Union(image.Rect(pl.x, pl.y, pl.x+o.w, pl.y+o.h))
		}
	}
	if box.Empty() {
		return nil, errPGSImage
	}
	return &pgsDecoded{placed: placed, palette: palette, objects: objects, box: box}, nil
}

// pgsRLE walks an object's run-length data: a non-zero byte is one pixel of
// that colour; 0 then a flag byte is a run (00: short run of colour 0,
// 01: long run of colour 0, 10: short run of the next byte's colour, 11:
// long run of it), or the end of a line when the flag is 0.
func pgsRLE(o *pgsObject, set func(x, y int, c uint8)) {
	x, y, d := 0, 0, o.data
	put := func(n int, c uint8) {
		for ; n > 0 && x < o.w; n-- {
			set(x, y, c)
			x++
		}
	}
	for len(d) > 0 && y < o.h {
		b := d[0]
		d = d[1:]
		if b != 0 {
			put(1, b)
			continue
		}
		if len(d) == 0 {
			return
		}
		f := d[0]
		d = d[1:]
		if f == 0 {
			x, y = 0, y+1
			continue
		}
		n := int(f & 0x3f)
		if f&0x40 != 0 {
			if len(d) == 0 {
				return
			}
			n = n<<8 | int(d[0])
			d = d[1:]
		}
		c := uint8(0)
		if f&0x80 != 0 {
			if len(d) == 0 {
				return
			}
			c = d[0]
			d = d[1:]
		}
		put(n, c)
	}
}

// PGSCaption is one caption of a PGS track: when it shows and its picture
// (a grayscale PNG, dark text on white).
type PGSCaption struct {
	Start, End int // ms
	PNG        []byte
}

// pgsSet is a display set read out of the file.
type pgsSet struct {
	at      int // ms
	payload []byte
}

// ReadPGSCaptions reads every indexed display set of the PGS track at
// position index of a Matroska file, whole, and decodes the ones that show
// a caption into pictures (#104). Timing follows ReadMKV's.
func ReadPGSCaptions(ctx context.Context, r io.ReaderAt, index int) ([]PGSCaption, error) {
	x, err := indexMKV(r, index)
	if err != nil {
		return nil, err
	}
	if x.track.codec != pgsCodec {
		return nil, ErrNotText
	}
	return readPGSCaptions(ctx, r, x, nil, func(p []byte) (image.Image, error) { return PGSImage(p) })
}

// PGSTrack is a PGS track of a Matroska file, its index read once, to cut
// out the pictures of a stretch of the film (#170).
type PGSTrack struct{ x mkvIndex }

// OpenPGS reads the index of the PGS track at position index.
func OpenPGS(r io.ReaderAt, index int) (*PGSTrack, error) {
	x, err := indexMKV(r, index)
	if err != nil {
		return nil, err
	}
	if x.track.codec != pgsCodec {
		return nil, ErrNotText
	}
	if len(x.entries) == 0 {
		return nil, ErrNotIndexed
	}
	return &PGSTrack{x}, nil
}

// pgsWindowLead is how far before a stretch the display sets are read: a
// caption showing at its start began before it, and its clear comes after.
const pgsWindowLead = 30_000

// Pictures cuts out the captions showing between from and to (ms), as the
// film shows them (PGSPicture), reading only the display sets indexed near
// that stretch.
func (t *PGSTrack) Pictures(ctx context.Context, r io.ReaderAt, from, to int) ([]PGSCaption, error) {
	ms := func(ticks int64) int { return int(ticks * t.x.timescale / 1e6) }
	keep := func(e cueEntry) bool { at := ms(e.time); return at >= from-pgsWindowLead && at <= to+pgsWindowLead }
	caps, err := readPGSCaptions(ctx, r, t.x, keep, func(p []byte) (image.Image, error) { return PGSPicture(p) })
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(caps, func(c PGSCaption) bool { return c.End <= from || c.Start > to }), nil
}

// readPGSCaptions reads the indexed display sets keep accepts (nil: all) and
// draws the ones that show a caption.
func readPGSCaptions(ctx context.Context, r io.ReaderAt, x mkvIndex, keep func(cueEntry) bool, draw func([]byte) (image.Image, error)) ([]PGSCaption, error) {
	var (
		mu       sync.Mutex
		firstErr error
		wg       sync.WaitGroup
		sem      = make(chan struct{}, 8)
		clusters = map[int64]bool{}
		sets     []pgsSet
	)
	for _, e := range x.entries {
		if keep != nil && !keep(e) {
			continue
		}
		if e.rel < 0 {
			if clusters[e.cluster] {
				continue
			}
			clusters[e.cluster] = true
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			s, err := pgsSetsAt(r, x, e)
			mu.Lock()
			defer mu.Unlock()
			sets = append(sets, s...)
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}()
	}
	wg.Wait()
	if err := cmpErr(ctx.Err(), firstErr); err != nil {
		return nil, err
	}
	slices.SortStableFunc(sets, func(a, b pgsSet) int { return a.at - b.at })
	ev := make([]pgsEvent, 0, len(sets))
	images := map[int][]byte{}
	for _, s := range sets {
		show, ok := pgsShows(s.payload)
		if !ok {
			continue
		}
		ev = append(ev, pgsEvent{s.at, show})
		if !show || images[s.at] != nil {
			continue
		}
		img, err := draw(s.payload)
		if err != nil {
			continue // a set that can't be drawn: its caption has no picture
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err == nil {
			images[s.at] = b.Bytes()
		}
	}
	var out []PGSCaption
	for _, c := range pgsCues(ev) {
		if p := images[c.Start]; p != nil {
			out = append(out, PGSCaption{c.Start, c.End, p})
		}
	}
	return out, nil
}

// pgsSetsAt reads the display sets an index entry points at: one block, or
// every block of the track in a cluster when the entry has no relative position.
func pgsSetsAt(r io.ReaderAt, x mkvIndex, e cueEntry) ([]pgsSet, error) {
	t := x.track
	ms := func(ticks int64) int { return int(ticks * x.timescale / 1e6) }
	if e.rel < 0 {
		_, data, err := elementAt(r, x.seg+e.cluster)
		if err != nil {
			return nil, err
		}
		var (
			base int64
			out  []pgsSet
		)
		one := func(d []byte) {
			n, rel, payload, ok := block(d)
			if !ok || n != t.number {
				return
			}
			if p, err := t.decode(payload); err == nil {
				out = append(out, pgsSet{ms(base + int64(rel)), p})
			}
		}
		err = children(data, func(id int64, d []byte) error {
			switch id {
			case idTimestamp:
				base = uintOf(d)
			case idSimpleBlock:
				one(d)
			case idBlockGroup:
				_ = children(d, func(id int64, d []byte) error {
					if id == idBlock {
						one(d)
					}
					return nil
				})
			}
			return nil
		})
		return out, err
	}
	cid, _, n, err := headerAt(r, x.seg+e.cluster)
	if err != nil || cid != idCluster {
		return nil, cmpErr(err, errors.New("mkv: Cue doesn't point at a Cluster"))
	}
	off := x.seg + e.cluster + int64(n) + e.rel
	id, size, hn, err := headerAt(r, off)
	if err != nil {
		return nil, err
	}
	off += int64(hn)
	if id == idBlockGroup {
		if id, size, hn, err = headerAt(r, off); err != nil {
			return nil, err
		}
		off += int64(hn)
	}
	if id != idSimpleBlock && id != idBlock || size <= 0 || size > maxElement {
		return nil, fmt.Errorf("mkv: Cue points at element %x, not a block", id)
	}
	data := make([]byte, size)
	if _, err := r.ReadAt(data, off); err != nil {
		return nil, err
	}
	_, _, payload, ok := block(data)
	if !ok {
		return nil, nil
	}
	if payload, err = t.decode(payload); err != nil {
		return nil, err
	}
	return []pgsSet{{ms(e.time), payload}}, nil // CueTime is the block's absolute timestamp
}
