package subtitles

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image/png"
	"os"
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

func TestPGSPicture(t *testing.T) {
	t.Parallel()
	img, err := PGSPicture(pgsDisplaySet(500, 900, [][]uint8{{0, 1, 2, 3}}))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 4 || b.Dy() != 1 {
		t.Fatalf("bounds = %v", b)
	}
	for _, c := range []struct {
		x       int
		light   bool
		visible bool
	}{
		{0, false, false}, // colour 0: nothing drawn, transparent
		{1, true, true},   // white text
		{2, false, true},  // black outline
		{3, false, false}, // transparent palette entry
	} {
		p := img.NRGBAAt(c.x, 0)
		if (p.A != 0) != c.visible || c.visible && (p.R > 128) != c.light {
			t.Errorf("pixel %d = %v", c.x, p)
		}
	}
	clear := append(pgsSegment(segPCS, []byte{0x07, 0x80, 0x04, 0x38, 0x10, 0, 2, 0, 0, 0, 0}), pgsSegment(segEND, nil)...)
	if _, err := PGSPicture(clear); !errors.Is(err, errPGSImage) {
		t.Errorf("clear = %v", err)
	}
}

func TestPGSTrackPictures(t *testing.T) {
	t.Parallel()
	rows := [][]uint8{{1, 1, 2, 0}, {0, 1, 1, 2}}
	clear := append(pgsSegment(segPCS, []byte{0x07, 0x80, 0x04, 0x38, 0x10, 0, 2, 0, 0, 0, 0}), pgsSegment(segEND, nil)...)
	sets := []pgsSet{{1000, pgsDisplaySet(10, 10, rows)}, {2500, clear}, {4000, pgsDisplaySet(20, 900, rows)}, {6000, clear},
		{20_000, pgsDisplaySet(20, 900, rows)}, {21_000, clear}}
	for _, withRel := range []bool{true, false} {
		r := bytes.NewReader(pgsSetsMKV(sets, withRel))
		tr, err := OpenPGS(r, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			from, to int
			starts   []int
		}{
			{0, 10_000, []int{1000, 4000}},
			{2000, 2000, []int{1000}}, // a caption showing at that moment
			{3000, 3500, nil},         // between captions
			{20_500, 20_500, []int{20_000}},
		} {
			got, err := tr.Pictures(context.Background(), r, c.from, c.to)
			if err != nil {
				t.Fatal(err)
			}
			var starts []int
			for _, g := range got {
				starts = append(starts, g.Start)
				if img, err := png.Decode(bytes.NewReader(g.PNG)); err != nil || img.Bounds().Dx() != 4 {
					t.Errorf("picture at %d: %v", g.Start, err)
				}
			}
			if fmt.Sprint(starts) != fmt.Sprint(c.starts) {
				t.Errorf("withRel %v, %d-%d: %v, want %v", withRel, c.from, c.to, starts, c.starts)
			}
		}
	}
	if _, err := OpenPGS(bytes.NewReader([]byte("nope")), 0); err == nil {
		t.Error("not a Matroska file: no error")
	}
}

func TestReadPGSCaptions(t *testing.T) {
	t.Parallel()
	rows := [][]uint8{{1, 1, 2, 0}, {0, 1, 1, 2}}
	clear := append(pgsSegment(segPCS, []byte{0x07, 0x80, 0x04, 0x38, 0x10, 0, 2, 0, 0, 0, 0}), pgsSegment(segEND, nil)...)
	sets := []pgsSet{{1000, pgsDisplaySet(10, 10, rows)}, {2500, clear}, {4000, pgsDisplaySet(20, 900, rows)}, {6000, clear}}
	for _, withRel := range []bool{true, false} {
		got, err := ReadPGSCaptions(context.Background(), bytes.NewReader(pgsSetsMKV(sets, withRel)), 0)
		if err != nil || len(got) != 2 {
			t.Fatalf("withRel %v: %d captions, %v", withRel, len(got), err)
		}
		if got[0].Start != 1000 || got[0].End != 2500 || got[1].Start != 4000 || got[1].End != 6000 {
			t.Errorf("withRel %v: timing %d-%d, %d-%d", withRel, got[0].Start, got[0].End, got[1].Start, got[1].End)
		}
		img, err := png.Decode(bytes.NewReader(got[0].PNG))
		if err != nil || img.Bounds().Dx() != 4 || img.Bounds().Dy() != 2 {
			t.Errorf("withRel %v: picture %v %v", withRel, img, err)
		}
	}
	// A text track is refused.
	if _, err := ReadPGSCaptions(context.Background(), bytes.NewReader([]byte("nope")), 0); err == nil {
		t.Error("not a Matroska file: no error")
	}
}

// testdata/pgs.mkv is a Matroska file with one English PGS track of three
// captions (made-up pictures of different widths), for the server's tests.
// UPDATE_TESTDATA=1 writes it again.
func TestPGSTestdata(t *testing.T) {
	t.Parallel()
	rows := func(w int) [][]uint8 {
		r := make([]uint8, w)
		for i := range r {
			r[i] = uint8(1 + (i*i/7+i/3)%3) // irregular, so the PNGs differ in size
		}
		return [][]uint8{r, r}
	}
	clear := append(pgsSegment(segPCS, []byte{0x07, 0x80, 0x04, 0x38, 0x10, 0, 2, 0, 0, 0, 0}), pgsSegment(segEND, nil)...)
	sets := []pgsSet{
		{1000, pgsDisplaySet(100, 900, rows(40))}, {3000, clear},
		{5000, pgsDisplaySet(100, 900, rows(60))}, {7000, clear},
		{9000, pgsDisplaySet(100, 900, rows(80))}, {11000, clear},
	}
	want := pgsSetsMKV(sets, true)
	if os.Getenv("UPDATE_TESTDATA") == "1" {
		if err := os.WriteFile("testdata/pgs.mkv", want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile("testdata/pgs.mkv")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("testdata/pgs.mkv is out of date (UPDATE_TESTDATA=1 writes it): %v", err)
	}
}
