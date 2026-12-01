package server

import (
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
)

// PGS in Matroska is a timing-only reference (#67), picked after every text track.
func TestPickReferencePGS(t *testing.T) {
	t.Parallel()
	sub := func(id int, codec, lang, key string) plex.Stream {
		return plex.Stream{ID: id, StreamType: plex.StreamSubtitle, Codec: codec, LanguageCode: lang, Key: key, Index: id}
	}
	item := func(container string, streams ...plex.Stream) plex.Metadata {
		return plex.Metadata{Media: []plex.Media{{Part: []plex.Part{{Key: "/library/parts/1/2/file." + container, Size: 1e9, Container: container, Stream: streams}}}}}
	}
	tests := []struct {
		name string
		m    plex.Metadata
		want int
	}{
		{"pgs only", item("mkv", sub(1, "pgs", "eng", ""), sub(2, "srt", "fra", "/library/streams/2")), 1},
		{"text wins over pgs", item("mkv", sub(1, "pgs", "eng", ""), sub(3, "srt", "deu", "/library/streams/3")), 3},
		{"pgs in mp4 unreadable", item("mp4", sub(1, "pgs", "eng", "")), 0},
		{"vobsub unreadable", item("mkv", sub(1, "vobsub", "eng", "")), 0},
		{"external pgs unreadable", item("mkv", sub(1, "pgs", "eng", "/library/streams/1")), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			streams := subtitleStreams(tt.m)
			if got := pickReference(streams, []string{"en"}, "fr"); got != tt.want {
				t.Fatalf("pickReference = %d, want %d (%+v)", got, tt.want, streams)
			}
			for _, s := range streams {
				if s.TimingOnly && (s.Kind != "embedded" || !s.Readable) {
					t.Fatalf("timing-only stream %+v", s)
				}
			}
		})
	}
}
