package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// An ignored show takes its episodes with it (new ones too); a movie is ignored
// on its own; nothing is written to Plex (#195).
func TestIgnoreShowAndMovie(t *testing.T) {
	t.Parallel()
	e := configured(t)
	en := func(id int) plex.Stream {
		return plex.Stream{ID: id, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: fmt.Sprintf("/library/streams/%d", id)}
	}
	episode := func(key string, index int) plex.Metadata {
		return plex.Metadata{RatingKey: key, Type: "episode", Title: "Ep", Index: index, ParentIndex: 1,
			Media: []plex.Media{{Part: []plex.Part{{ID: 600 + index, Stream: []plex.Stream{en(10 + index)}}}}}}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "Zodiac"},
		plex.Metadata{RatingKey: "102", Type: "movie", Title: "Heat"})
	e.pms.AddSection(plex.Section{Key: "2", Type: "show", Title: "Séries", Language: "fr-FR"})
	e.pms.SetItems("2", plex.Metadata{RatingKey: "201", Type: "show", Title: "Duel Show"})
	e.pms.SetChildren("201", plex.Metadata{RatingKey: "2011", Type: "season", Title: "Season 1", Index: 1})
	e.pms.SetChildren("2011", episode("20111", 1), episode("20112", 2))
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	states := func() string {
		var o struct {
			Items []subtitles.OverviewRow `json:"items"`
		}
		e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
		var s []string
		for _, r := range o.Items {
			s = append(s, r.RatingKey+"="+r.State)
		}
		return strings.Join(s, " ")
	}
	if got := states(); strings.Contains(got, "ignored") {
		t.Fatalf("states before = %s", got)
	}

	// An episode can't be ignored on its own; its show can, from the item route.
	if r := e.do(http.MethodPut, "/api/items/20111/ignore", ""); r.Code != http.StatusBadRequest {
		t.Errorf("ignore an episode = %d %s", r.Code, r.Body)
	}
	var ig struct {
		Ignored   bool   `json:"ignored"`
		IgnoredAt string `json:"ignored_at"`
		ByShow    bool   `json:"by_show"`
		Owner     struct {
			RatingKey string `json:"rating_key"`
		} `json:"owner"`
	}
	if r := e.do(http.MethodPut, "/api/items/201/ignore", ""); r.Code != http.StatusOK {
		t.Fatalf("ignore show = %d %s", r.Code, r.Body)
	} else {
		r.decode(t, &ig)
	}
	if !ig.Ignored || ig.IgnoredAt == "" || ig.ByShow {
		t.Errorf("show ignore = %+v", ig)
	}
	e.do(http.MethodGet, "/api/items/20112/ignore", "").decode(t, &ig)
	if !ig.Ignored || !ig.ByShow || ig.Owner.RatingKey != "201" {
		t.Errorf("episode ignore = %+v", ig)
	}
	if got := states(); got != "20111=ignored 20112=ignored 102=missing 101=missing" {
		t.Errorf("states with the show ignored = %s", got)
	}

	// A new episode follows its show.
	e.pms.SetChildren("2011", episode("20111", 1), episode("20112", 2), episode("20113", 3))
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("rescan = %+v", st.Scan)
	}
	if got := states(); !strings.Contains(got, "20113=ignored") {
		t.Errorf("new episode = %s", got)
	}

	// Find subtitles and the AI check leave ignored rows out.
	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["20111","20112"],"source":"plex"}`); r.Code != http.StatusBadRequest {
		t.Errorf("Find subtitles on ignored rows = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/check", `{"keys":["20111"]}`); r.Code != http.StatusBadRequest {
		t.Errorf("AI check on ignored rows = %d %s", r.Code, r.Body)
	}

	// The selection bar: a movie and an episode (its show) at once, then back.
	var ch struct {
		Changed int `json:"changed"`
	}
	if r := e.do(http.MethodPost, "/api/subtitles/ignore", `{"keys":["101","20111","20112"],"ignore":false}`); r.Code != http.StatusOK {
		t.Fatalf("stop ignoring = %d %s", r.Code, r.Body)
	} else {
		r.decode(t, &ch)
	}
	if ch.Changed != 2 || strings.Contains(states(), "ignored") {
		t.Errorf("stop ignoring: changed %d, states %s", ch.Changed, states())
	}
	e.do(http.MethodPost, "/api/subtitles/ignore", `{"keys":["101"],"ignore":true}`).decode(t, &ch)
	if got := states(); !strings.Contains(got, "101=ignored") || !strings.Contains(got, "102=missing") || strings.Contains(got, "20111=ignored") {
		t.Errorf("states with the movie ignored = %s", got)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/ignore", `{"keys":["101"]}`); r.Code != http.StatusBadRequest {
		t.Errorf("no ignore flag = %d", r.Code)
	}
	if r := e.do(http.MethodDelete, "/api/items/101/ignore", ""); r.Code != http.StatusOK {
		t.Errorf("delete ignore = %d %s", r.Code, r.Body)
	}
	if got := states(); strings.Contains(got, "ignored") {
		t.Errorf("states after = %s", got)
	}
}

func TestIgnoreKeepsWorkInFlight(t *testing.T) {
	for _, st := range []string{subtitles.StateInProgress, subtitles.StateReady} {
		r := subtitles.OverviewRow{State: st}
		r.Ignore("2026-12-15T12:00:00Z")
		if r.State != st || r.IgnoredAt == "" {
			t.Errorf("%s: %+v", st, r)
		}
	}
	r := subtitles.OverviewRow{State: subtitles.StateSynced}
	if r.Ignore("x"); r.State != subtitles.StateIgnored {
		t.Errorf("synced row = %s", r.State)
	}
}
