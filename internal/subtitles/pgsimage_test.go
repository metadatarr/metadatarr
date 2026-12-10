package subtitles

import (
	"encoding/binary"
	"errors"
	"testing"
)

// pgsSegment encodes one segment: type, size, data.
func pgsSegment(typ byte, d []byte) []byte {
	return append([]byte{typ, byte(len(d) >> 8), byte(len(d))}, d...)
}

// pgsRun encodes rows of colour indexes as PGS run-length data, using
// every kind of run.
func pgsRun(rows [][]uint8) []byte {
	var out []byte
	for _, row := range rows {
		for i := 0; i < len(row); {
			j := i
			for j < len(row) && row[j] == row[i] {
				j++
			}
			n, c := j-i, row[i]
			switch {
			case c != 0 && n == 1:
				out = append(out, c)
			case c == 0 && n < 64:
				out = append(out, 0, byte(n))
			case c == 0:
				out = append(out, 0, 0x40|byte(n>>8), byte(n))
			case n < 64:
				out = append(out, 0, 0x80|byte(n), c)
			default:
				out = append(out, 0, 0xc0|byte(n>>8), byte(n), c)
			}
			i = j
		}
		out = append(out, 0, 0)
	}
	return out
}

// pgsDisplaySet makes a display set showing one object made of rows at x, y,
// its RLE split over two ODS fragments.
func pgsDisplaySet(x, y int, rows [][]uint8) []byte {
	pcs := []byte{0x07, 0x80, 0x04, 0x38, 0x10, 0, 1, 0x80, 0, 0, 1, 0, 1, 0, 0}
	pcs = binary.BigEndian.AppendUint16(pcs, uint16(x))
	pcs = binary.BigEndian.AppendUint16(pcs, uint16(y))
	pds := []byte{0, 0,
		1, 235, 128, 128, 255, // white
		2, 16, 128, 128, 255, // black outline
		3, 200, 128, 128, 0} // transparent
	rle := pgsRun(rows)
	half := len(rle) / 2
	first := []byte{0, 1, 0, 0x80}
	first = append(first, byte((len(rle)+4)>>16), byte((len(rle)+4)>>8), byte(len(rle)+4))
	first = binary.BigEndian.AppendUint16(first, uint16(len(rows[0])))
	first = binary.BigEndian.AppendUint16(first, uint16(len(rows)))
	first = append(first, rle[:half]...)
	last := append([]byte{0, 1, 0, 0x40}, rle[half:]...)
	var ds []byte
	ds = append(ds, pgsSegment(segPCS, pcs)...)
	ds = append(ds, pgsSegment(segPDS, pds)...)
	ds = append(ds, pgsSegment(segODS, first)...)
	ds = append(ds, pgsSegment(segODS, last)...)
	return append(ds, pgsSegment(segEND, nil)...)
}

func TestPGSImage(t *testing.T) {
	t.Parallel()
	long := make([]uint8, 300) // a long run of colour 0, then of colour 1
	for i := 100; i < 300; i++ {
		long[i] = 1
	}
	rows := [][]uint8{
		long,
		append([]uint8{0, 1, 2, 2, 3}, make([]uint8, 295)...),
	}
	img, err := PGSImage(pgsDisplaySet(500, 900, rows))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 300 || b.Dy() != 2 {
		t.Fatalf("bounds = %v", b)
	}
	for _, c := range []struct {
		x, y int
		want uint8
	}{
		{0, 0, 255},  // colour 0: no palette entry, nothing drawn
		{150, 0, 20}, // white text: dark
		{1, 1, 20},
		{2, 1, 239}, // black outline: light
		{4, 1, 255}, // transparent
	} {
		if got := img.GrayAt(c.x, c.y).Y; got != c.want {
			t.Errorf("pixel %d,%d = %d, want %d", c.x, c.y, got, c.want)
		}
	}

	// A display set that clears the screen has no picture.
	clear := pgsSegment(segPCS, []byte{0x07, 0x80, 0x04, 0x38, 0x10, 0, 2, 0, 0, 0, 0})
	if _, err := PGSImage(append(clear, pgsSegment(segEND, nil)...)); !errors.Is(err, errPGSImage) {
		t.Errorf("clear = %v", err)
	}
	// Truncated data fails cleanly.
	if _, err := PGSImage(pgsDisplaySet(0, 0, rows)[:20]); err == nil {
		t.Error("truncated set decoded")
	}
}
