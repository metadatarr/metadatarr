package server

import (
	"net/http"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// #117: an item Plex holds twice lists both files in the subtitle list, each
// with its resolution and its subtitles; an item with one file lists none.
func TestSubtitleOverviewVersions(t *testing.T) {
	t.Parallel()
	e := configured(t)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1",
		plex.Metadata{RatingKey: "101", Type: "movie", Title: "Twice", Year: 2001, Media: []plex.Media{
			{ID: 1, VideoResolution: "4k", Part: []plex.Part{{ID: 11, File: "/m/Twice.2160p.mkv", Stream: []plex.Stream{
				{ID: 1, StreamType: 3, Codec: "srt", LanguageTag: "fr", Key: "/library/streams/1"},
				{ID: 2, StreamType: 3, Codec: "srt", LanguageCode: "eng"}}}}},
			{ID: 2, VideoResolution: "1080", Part: []plex.Part{{ID: 12, File: "/m/Twice.1080p.mkv", Stream: []plex.Stream{
				{ID: 3, StreamType: 3, Codec: "srt", LanguageTag: "fr", Key: "/library/streams/3"},
				{ID: 4, StreamType: 3, Codec: "srt", LanguageTag: "fr", Key: "/library/streams/4"}}}}}}},
		plex.Metadata{RatingKey: "102", Type: "movie", Title: "Once", Year: 2002, Media: []plex.Media{
			{ID: 3, VideoResolution: "1080", Part: []plex.Part{{ID: 13, File: "/m/Once.mkv"}}}}})
	e.scanAll()
	var out struct {
		Items []subtitles.OverviewRow `json:"items"`
	}
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &out)
	got := map[string]subtitles.OverviewRow{}
	for _, r := range out.Items {
		got[r.RatingKey] = r
	}
	v := got["101"].Versions
	if len(v) != 2 || v[0].Resolution != "2160p" || v[1].Resolution != "1080p" ||
		len(v[0].External) != 1 || len(v[0].Embedded) != 1 || v[0].Embedded[0] != "en" ||
		len(v[1].External) != 2 || v[1].External[0] != "fr" {
		t.Errorf("101 versions = %+v", v)
	}
	if got["102"].Versions != nil {
		t.Errorf("102 versions = %+v", got["102"].Versions)
	}
}
