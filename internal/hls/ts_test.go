package hls

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// pkt makes one 188-byte TS packet; a short payload is padded by an
// adaptation field of stuffing, as muxers do.
func pkt(pid int, pusi bool, payload []byte) []byte {
	p := bytes.Repeat([]byte{0xFF}, tsPacket)
	p[0], p[1], p[2] = 0x47, byte(pid>>8)&0x1F, byte(pid)
	if pusi {
		p[1] |= 0x40
	}
	room := tsPacket - 4
	if pad := room - len(payload); pad > 0 {
		p[3] = 0x30
		p[4] = byte(pad - 1)
		if pad > 1 {
			p[5] = 0
		}
		copy(p[4+pad:], payload)
		return p
	}
	p[3] = 0x10
	copy(p[4:], payload)
	return p
}

func TestDemuxAudio(t *testing.T) {
	pat := []byte{0, 0, 0xB0, 13, 0, 1, 0xC1, 0, 0, 0, 1, 0xE1, 0x00, 0, 0, 0, 0}
	pmt := []byte{0, 2, 0xB0, 23, 0, 1, 0xC1, 0, 0, 0xE1, 0x01, 0xF0, 0,
		0x1B, 0xE1, 0x01, 0xF0, 0, // video, PID 0x101
		0x03, 0xE1, 0x02, 0xF0, 0, // MP3, PID 0x102
		0, 0, 0, 0}
	var ts []byte
	ts = append(ts, pkt(0, true, pat)...)
	ts = append(ts, pkt(0x100, true, pmt)...)
	ts = append(ts, pkt(0x101, true, []byte{0, 0, 1, 0xE0, 0, 0, 0x80, 0, 0, 'V', 'V'})...)
	ts = append(ts, pkt(0x102, true, []byte{0, 0, 1, 0xC0, 0, 0, 0x80, 0, 0, 'A', 'B'})...)
	ts = append(ts, pkt(0x102, false, []byte{'C', 'D'})...)

	got, err := DemuxAudio(ts)
	if err != nil || got.Format != "mp3" {
		t.Fatalf("got %v, %v", got.Format, err)
	}
	if !bytes.HasPrefix(got.Data, []byte("ABCD")) {
		t.Fatalf("audio = %q", got.Data[:8])
	}
	if a, err := DemuxAudio(bytes.Repeat([]byte{0x47}, 188)[:188]); err != nil || len(a.Data) != 0 {
		t.Fatalf("stub segment: %v %v", len(a.Data), err)
	}
	if a, err := DemuxAudio(nil); err != nil || len(a.Data) != 0 {
		t.Fatalf("empty: %v", err)
	}
}

func TestParsePlaylist(t *testing.T) {
	master := ParsePlaylist([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nsession/x/base/index.m3u8\n"))
	if len(master.Variants) != 1 || master.Variants[0] != "session/x/base/index.m3u8" {
		t.Fatalf("variants %v", master.Variants)
	}
	media := ParsePlaylist([]byte("#EXTM3U\n#EXT-X-TARGETDURATION:8\n#EXTINF:8.000,\n00000.ts\n#EXTINF:3.5,\n00001.ts\n#EXT-X-ENDLIST\n"))
	if media.Target != 8 || len(media.Segments) != 2 || media.Segments[1].Duration != 3.5 {
		t.Fatalf("media %+v", media)
	}
}

type fakeSrc struct{ files map[string][]byte }

func (f fakeSrc) Master(context.Context) ([]byte, error) {
	return []byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nsession/s/base/index.m3u8\n"), nil
}

func (f fakeSrc) File(_ context.Context, rel string) ([]byte, error) {
	if b, ok := f.files[rel]; ok {
		return b, nil
	}
	return nil, errors.New("no " + rel)
}

func TestReaderChunks(t *testing.T) {
	seg := func(b byte) []byte {
		pat := []byte{0, 0, 0xB0, 13, 0, 1, 0xC1, 0, 0, 0, 1, 0xE1, 0x00, 0, 0, 0, 0}
		pmt := []byte{0, 2, 0xB0, 23, 0, 1, 0xC1, 0, 0, 0xE1, 0x01, 0xF0, 0, 0x03, 0xE1, 0x02, 0xF0, 0, 0, 0, 0, 0}
		var ts []byte
		ts = append(ts, pkt(0, true, pat)...)
		ts = append(ts, pkt(0x100, true, pmt)...)
		return append(ts, pkt(0x102, true, []byte{0, 0, 1, 0xC0, 0, 0, 0x80, 0, 0, b})...)
	}
	f := fakeSrc{files: map[string][]byte{"session/s/base/index.m3u8": []byte(
		"#EXTM3U\n#EXT-X-TARGETDURATION:8\n#EXTINF:8,\n0.ts\n#EXTINF:8,\n1.ts\n#EXTINF:8,\n2.ts\n#EXT-X-ENDLIST\n"),
		"session/s/base/0.ts": seg('a'), "session/s/base/1.ts": seg('b'), "session/s/base/2.ts": seg('c')}}
	r := &Reader{Src: f, Segs: 2}
	var got []Chunk
	if err := r.Read(context.Background(), func(c Chunk) error { got = append(got, c); return nil }); err != nil {
		t.Fatal(err)
	}
	if r.Total != 24 || len(got) != 2 {
		t.Fatalf("total %v chunks %d", r.Total, len(got))
	}
	if got[0].Start != 0 || got[0].Tail != 8 || got[0].Audio.Data[0] != 'a' || !bytes.Contains(got[0].Audio.Data, []byte("c")) {
		t.Fatalf("chunk 0 = %+v", got[0])
	}
	if got[1].Start != 16 || got[1].Tail != 0 || len(got[1].Audio.Data) == 0 || got[1].Audio.Data[0] != 'c' {
		t.Fatalf("chunk 1 = %+v", got[1])
	}
}
