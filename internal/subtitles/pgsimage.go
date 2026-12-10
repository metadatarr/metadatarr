package subtitles

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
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

// PGSImage decodes a display set into a grayscale picture of its captions,
// dark text on white, cropped to the objects it shows. It answers
// errPGSImage for a set that clears the screen or carries no object.
func PGSImage(payload []byte) (*image.Gray, error) {
	var (
		placed  []pgsPlacement
		palette [256]struct{ y, a uint8 }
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
				palette[p[0]].y, palette[p[0]].a = p[1], p[4]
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
	img := image.NewGray(image.Rect(0, 0, box.Dx(), box.Dy()))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	for _, pl := range placed {
		o := objects[pl.id]
		if o == nil {
			continue
		}
		ox, oy := pl.x-box.Min.X, pl.y-box.Min.Y
		pgsRLE(o, func(x, y int, c uint8) {
			// Light text with a dark outline, on nothing: the pixel's
			// brightness over black, inverted to dark text on white.
			e := palette[c]
			if e.a == 0 {
				return
			}
			v := uint16(e.y) * uint16(e.a) / 255
			img.SetGray(ox+x, oy+y, color.Gray{Y: 255 - uint8(v)})
		})
	}
	return img, nil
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
