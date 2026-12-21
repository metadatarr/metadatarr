package plextest_test

import (
	"bytes"
	"testing"

	"github.com/metadatarr/metadatarr/internal/hls"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
)

func TestAudioTSDemuxes(t *testing.T) {
	audio := bytes.Repeat([]byte("abc"), 200)
	got, err := hls.DemuxAudio(plextest.AudioTS(audio))
	if err != nil || got.Format != "mp3" || !bytes.Equal(got.Data, audio) {
		t.Fatalf("format %q, %d bytes, %v", got.Format, len(got.Data), err)
	}
}
