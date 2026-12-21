package subtitles

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"sync/atomic"
	"testing"
)

// testdata/subs.mkv and subs.mp4 (16 s of 16x16 video, ~3 KB) were made with
//
//	ffmpeg -f lavfi -i color=black:s=16x16:r=2:d=16 -i en.srt -i fr.ass -map 0 -map 1 -map 2 \
//	  -c:v libx264 -g 4 -c:s copy subs.mkv
//	ffmpeg -f lavfi -i color=black:s=16x16:r=2:d=16 -i en.srt -map 0 -map 1 -c:v libx264 -c:s mov_text subs.mp4
//
// where fr.ass is en.srt converted by ffmpeg. ffmpeg's Cues index subtitle blocks.
var fixtureCues = []Cue{
	{1000, 2500, "Hello there."},
	{4000, 6000, "<i>How are you?</i>"},
	{8200, 9900, "Fine, thanks.\nTwo lines."},
	{12000, 14000, "Ça va très bien."},
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReadEmbedded(t *testing.T) {
	t.Parallel()
	mkv, mp4 := fixture(t, "subs.mkv"), fixture(t, "subs.mp4")
	// The Cues element (and its SeekHead entry) renamed: the file has no index.
	unindexed := bytes.ReplaceAll(mkv, []byte{0x1C, 0x53, 0xBB, 0x6B}, []byte{0x1C, 0x53, 0xBB, 0x6C})
	plain := append([]Cue{}, fixtureCues...)
	plain[1].Text = "How are you?" // tx3g styles are boxes, not tags
	ctx := context.Background()
	tests := []struct {
		name    string
		read    func(index int) ([]Cue, error)
		index   int
		want    []Cue
		wantErr error
	}{
		{"mkv srt", func(i int) ([]Cue, error) { return ReadMKV(ctx, bytes.NewReader(mkv), i) }, 1, fixtureCues, nil},
		{"mkv ass", func(i int) ([]Cue, error) { return ReadMKV(ctx, bytes.NewReader(mkv), i) }, 2, fixtureCues, nil},
		{"mkv video track", func(i int) ([]Cue, error) { return ReadMKV(ctx, bytes.NewReader(mkv), i) }, 0, nil, ErrNotText},
		{"mkv no such track", func(i int) ([]Cue, error) { return ReadMKV(ctx, bytes.NewReader(mkv), i) }, 7, nil, ErrNotText},
		{"mkv without cues", func(i int) ([]Cue, error) { return ReadMKV(ctx, bytes.NewReader(unindexed), i) }, 1, nil, ErrNotIndexed},
		{"mkv full scan", func(i int) ([]Cue, error) {
			m, err := ScanMKV(ctx, bytes.NewReader(unindexed), nil)
			return m[i], err
		}, 2, fixtureCues, nil},
		{"mp4 tx3g", func(i int) ([]Cue, error) { return ReadMP4(ctx, bytes.NewReader(mp4), int64(len(mp4)), i) }, 1, plain, nil},
		{"mp4 video track", func(i int) ([]Cue, error) { return ReadMP4(ctx, bytes.NewReader(mp4), int64(len(mp4)), i) }, 0, nil, ErrNotText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.read(tt.index)
			if !errors.Is(err, tt.wantErr) || (tt.want != nil && !reflect.DeepEqual(got, tt.want)) {
				t.Fatalf("got %+v, %v; want %+v, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestReadMP4NotMP4(t *testing.T) {
	t.Parallel()
	mkv := fixture(t, "subs.mkv")
	if c, err := ReadMP4(context.Background(), bytes.NewReader(mkv), int64(len(mkv)), 1); err == nil {
		t.Fatalf("ReadMP4(mkv) = %v, want an error", c)
	}
}

func TestScanMKVTruncated(t *testing.T) {
	t.Parallel()
	mkv := fixture(t, "subs.mkv")
	var last int64
	m, err := ScanMKV(context.Background(), bytes.NewReader(mkv[:len(mkv)*2/3]), func(n int64) { last = n })
	if err != nil || len(m[1]) == 0 || len(m[1]) >= len(fixtureCues) || last == 0 {
		t.Fatalf("truncated scan = %v, %v (progress %d)", m, err, last)
	}
}

// exactReader counts the reads of a file served like Plex: ReadAt in 64 KB
// chunks, ReadRangeAt exactly (#243).
type exactReader struct {
	b              []byte
	chunked, exact atomic.Int64
	bytesRead      atomic.Int64
}

func (e *exactReader) ReadAt(p []byte, off int64) (int, error) {
	e.chunked.Add(1)
	e.bytesRead.Add(64 << 10)
	return bytes.NewReader(e.b).ReadAt(p, off)
}

func (e *exactReader) ReadRangeAt(p []byte, off int64) (int, error) {
	e.exact.Add(1)
	e.bytesRead.Add(int64(len(p)))
	return bytes.NewReader(e.b).ReadAt(p, off)
}

func TestReadMKVExactReader(t *testing.T) {
	t.Parallel()
	mkv := fixture(t, "subs.mkv")
	r := &exactReader{b: mkv}
	got, err := ReadMKV(context.Background(), r, 1)
	if err != nil || !reflect.DeepEqual(got, fixtureCues) {
		t.Fatalf("got %+v, %v; want %+v", got, err, fixtureCues)
	}
	if r.exact.Load() == 0 {
		t.Fatal("no block was read with an exact range")
	}
	// The cluster header is read for the first cue only (or until its size is
	// known): the other cues cost one exact read each.
	if r.exact.Load() < int64(len(fixtureCues))-1 {
		t.Errorf("exact reads = %d, want at least %d", r.exact.Load(), len(fixtureCues)-1)
	}
}
