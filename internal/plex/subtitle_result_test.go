package plex

import (
	"encoding/json"
	"testing"
)

func TestSubtitleResultDecodesPlexScalars(t *testing.T) {
	tests := []struct {
		name, body string
		want       SubtitleResult
	}{
		{"typed", `{"key":"/library/metadata/1/subtitles/a","sourceKey":"os://1","providerTitle":"OpenSubtitles","title":"A.720p",
			"score":40,"hearingImpaired":false,"forced":true}`,
			SubtitleResult{Key: "/library/metadata/1/subtitles/a", SourceKey: "os://1", ProviderTitle: "OpenSubtitles", Title: "A.720p", Score: 40, Forced: true}},
		{"strings", `{"key":"k","score":"12.5","hearingImpaired":"1","forced":"0","languageCode":"fre"}`,
			SubtitleResult{Key: "k", Score: 12.5, HearingImpaired: true, LanguageCode: "fre"}},
		{"numbers", `{"key":1234,"sourceKey":5,"hearingImpaired":0,"forced":1}`,
			SubtitleResult{Key: "1234", SourceKey: "5", Forced: true}},
		{"nulls and objects", `{"key":"k","score":null,"title":{"x":1},"perfectMatch":true}`, SubtitleResult{Key: "k"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got SubtitleResult
			if err := json.Unmarshal([]byte(tt.body), &got); err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
	// A whole MediaContainer with mixed types still decodes.
	var mc struct {
		MediaContainer struct {
			Stream []SubtitleResult `json:"Stream"`
		} `json:"MediaContainer"`
	}
	if err := json.Unmarshal([]byte(`{"MediaContainer":{"size":2,"Stream":[{"key":"a","score":"3"},{"key":"b","score":4}]}}`), &mc); err != nil ||
		len(mc.MediaContainer.Stream) != 2 || mc.MediaContainer.Stream[0].Score != 3 {
		t.Fatalf("container = %+v, %v", mc, err)
	}
}
