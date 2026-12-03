package server

import (
	"bytes"
	"encoding/binary"
	"math"
	"net/http"
	"testing"

	"github.com/metadatarr/metadatarr/internal/opensubtitles/opensubtitlestest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// el encodes an EBML element with an 8-byte size.
func el(id uint32, data ...[]byte) []byte {
	idb := binary.BigEndian.AppendUint32(nil, id)
	for len(idb) > 1 && idb[0] == 0 {
		idb = idb[1:]
	}
	body := bytes.Join(data, nil)
	return bytes.Join([][]byte{idb, {0x01}, binary.BigEndian.AppendUint64(nil, uint64(len(body)))[1:], body}, nil)
}

func elUint(id uint32, v uint64) []byte { return el(id, binary.BigEndian.AppendUint64(nil, v)) }

// speechMKV is Plex's transcoder for a film whose speech is cues: 16 kHz mono
// PCM in Matroska from the offset asked, with the film's timestamps (copyts),
// a tone while a cue is shown and near silence otherwise.
func speechMKV(cues []subtitles.Cue) func(string, int) []byte {
	return func(_ string, off int) []byte {
		tracks := el(0x1654AE6B, el(0xAE, elUint(0xD7, 1), elUint(0x83, 2), el(0x86, []byte("A_PCM/INT/LIT")),
			el(0xE1, el(0xB5, binary.BigEndian.AppendUint32(nil, math.Float32bits(16000))), elUint(0x9F, 1), elUint(0x6264, 16))))
		body := [][]byte{elUint(0xE7, uint64(off))}
		n := subtitles.SpotLength + 500
		speaking := make([]bool, n) // per ms from off
		for _, c := range cues {
			for ms := max(c.Start-off, 0); ms < min(c.End-off, n); ms++ {
				speaking[ms] = true
			}
		}
		for b := range n / 100 {
			pcm := make([]byte, 0, 3200)
			for i := range 1600 {
				x := 0.001 * math.Sin(float64(i))
				if speaking[b*100+i/16] {
					x = 0.4 * math.Sin(2*math.Pi*440*float64(i)/16000)
				}
				pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(x*32767)))
			}
			rel := b * 100
			body = append(body, el(0xA3, []byte{0x81, byte(rel >> 8), byte(rel), 0x80}, pcm))
		}
		return append(el(0x1A45DFA3), el(0x18538067, tracks, el(0x1F43B675, body...))...)
	}
}

// A film without a reference: the batch scores its candidates on the audio (#75).
func TestSubtitleBatchAudio(t *testing.T) {
	t.Parallel()
	e := configured(t)
	speech := track(7, 400, 0, "Bonjour")
	e.pms.AudioClip = speechMKV(speech)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "201", Type: "movie", Title: "Movie 201", Year: 2000, Guids: []plex.GUID{{ID: "imdb://tt201"}},
		Media: []plex.Media{{ID: 301, Duration: 25 * 60_000, Part: []plex.Part{{ID: 401, File: "/movies/Movie.201.1080p.BluRay.mkv",
			Stream: []plex.Stream{{ID: 21, StreamType: 3, Codec: "pgs", LanguageCode: "eng"}}}}}}})
	e.opensubs.Add(
		opensubtitlestest.Sub{FileID: 1, FileName: "late.srt", Release: "Movie.201.1080p.BluRay", Language: "fr", IMDbID: "201",
			Text: string(subtitles.FormatSRT(track(7, 400, 1500, "Bonjour")))},
		opensubtitlestest.Sub{FileID: 2, FileName: "good.srt", Release: "Other.DVDRip", Language: "fr", IMDbID: "201",
			Text: string(subtitles.FormatSRT(speech))},
	)
	e.scanAll()
	if r := e.do(http.MethodPut, "/api/settings", `{"opensubtitles_api_key":"os-key","opensubtitles_username":"neo","opensubtitles_password":"zion"}`); r.Code != http.StatusOK {
		t.Fatalf("settings = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["201"]}`); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	it := batchItem(t, e.waitBatch(), "201")
	if it.Status != subtitles.BatchReady || it.Tried != 2 || it.Release != "Other.DVDRip" || it.Score < 80 {
		t.Errorf("201 = %+v", it)
	}
	if n := e.pms.TranscodeStops(); n != subtitles.SpotClips {
		t.Errorf("%d transcodes stopped, want %d", n, subtitles.SpotClips)
	}
}

// Re-check of a subtitle without a reference: scored on the audio, unless Plex is playing (#75).
func TestRecheckAudio(t *testing.T) {
	t.Parallel()
	e := configured(t)
	speech := track(8, 400, 0, "Bonjour")
	e.pms.AudioClip = speechMKV(speech)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "301", Type: "movie", Title: "Movie 301", Year: 2000,
		Media: []plex.Media{{ID: 302, Duration: 25 * 60_000, Part: []plex.Part{{ID: 402, File: "/movies/Movie.301.mkv",
			Stream: []plex.Stream{{ID: 31, StreamType: 3, Codec: "srt", LanguageCode: "fre", Key: "/library/streams/31"}}}}}}})
	e.pms.SetSubtitleText(31, string(subtitles.FormatSRT(speech)))
	e.scanAll()
	check := func() subtitles.SyncCheck {
		t.Helper()
		var out struct{ Check subtitles.SyncCheck }
		r := e.do(http.MethodPost, "/api/items/301/subtitles/sync", "")
		if r.Code != http.StatusOK {
			t.Fatalf("re-check = %d %s", r.Code, r.Body)
		}
		r.decode(t, &out)
		return out.Check
	}
	e.pms.SetSessions(1)
	if c := check(); c.Status != subtitles.SyncNoReference {
		t.Errorf("while Plex plays: %+v, want no_reference", c)
	}
	e.pms.SetSessions(0)
	if c := check(); c.Status != subtitles.SyncChecked || c.Fit != subtitles.FitAudio || c.Score < 80 {
		t.Errorf("audio check: %+v", c)
	}
}
