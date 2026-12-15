package server

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
)

func TestAIPresetRoutes(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedSubtitles(e)
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999,
		Guids: []plex.GUID{{ID: "tmdb://603"}},
		Media: []plex.Media{{ID: 401, Part: []plex.Part{{ID: 501, Stream: []plex.Stream{
			{ID: 11, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/11"},
		}}}}}})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 603, Title: "The Matrix", Year: 1999, Language: "en",
		Translations: []tmdb.Translation{{Language: "en", Overview: "A hacker learns the truth."}}})
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	e.ai.Reply = fakeSubtitleModel

	var list struct {
		Presets []struct {
			ai.Preset
			Estimate *ai.PresetEstimate `json:"estimate"`
		} `json:"presets"`
	}
	if r := e.do(http.MethodGet, "/api/ai/presets", ""); r.Code != http.StatusOK {
		t.Fatalf("presets = %d %s", r.Code, r.Body)
	} else {
		r.decode(t, &list)
	}
	if len(list.Presets) != 3 || list.Presets[0].Estimate == nil {
		t.Fatalf("presets = %+v", list.Presets)
	}
	low := list.Presets[0].Preset

	// Create, rename, delete.
	r := e.do(http.MethodPost, "/api/ai/presets", `{"name":"Test","steps":{"translate":{"model":"google/gemini-3.1-flash-lite"}},"batch":false}`)
	var created struct {
		Preset ai.Preset `json:"preset"`
	}
	r.decode(t, &created)
	if r.Code != http.StatusCreated || created.Preset.ID == 0 {
		t.Fatalf("create = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/ai/presets", `{"name":"No model","steps":{}}`); r.Code != http.StatusBadRequest {
		t.Errorf("create without a translate model = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodDelete, fmt.Sprintf("/api/ai/presets/%d", created.Preset.ID), ""); r.Code != http.StatusNoContent {
		t.Errorf("delete = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPut, "/api/ai/presets/999", `{"name":"X","steps":{"translate":{"model":"m"}}}`); r.Code != http.StatusNotFound {
		t.Errorf("update unknown = %d", r.Code)
	}

	// The film gets Low cost: its estimate and its job use it.
	var item struct {
		Preset      ai.Preset `json:"preset"`
		OwnPresetID int64     `json:"own_preset_id"`
	}
	e.do(http.MethodGet, "/api/items/101/ai-preset", "").decode(t, &item)
	if item.OwnPresetID != 0 || !item.Preset.IsDefault {
		t.Fatalf("item preset before = %+v", item)
	}
	if r := e.do(http.MethodPut, "/api/items/101/ai-preset", fmt.Sprintf(`{"preset_id":%d}`, low.ID)); r.Code != http.StatusOK {
		t.Fatalf("set item preset = %d %s", r.Code, r.Body)
	} else {
		r.decode(t, &item)
	}
	if item.OwnPresetID != low.ID {
		t.Fatalf("item preset after = %+v", item)
	}
	var est struct {
		estimateResponse
		Preset struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
			Own  bool   `json:"own"`
		} `json:"preset"`
	}
	e.do(http.MethodGet, "/api/items/101/subtitles/translate?lang=fr", "").decode(t, &est)
	if est.Preset.Name != ai.PresetLowCost || !est.Preset.Own || est.Mode != ai.ModeBatch || len(est.Estimate.Steps) != 2 {
		t.Fatalf("estimate with Low cost = %+v", est)
	}
	// The plan's choice for this job wins.
	best := list.Presets[2].Preset
	e.do(http.MethodGet, fmt.Sprintf("/api/items/101/subtitles/translate?lang=fr&preset=%d", best.ID), "").decode(t, &est)
	if est.Preset.Name != ai.PresetBestQuality || est.Preset.Own {
		t.Fatalf("estimate with Best quality = %+v", est)
	}
	job, _ := e.translate(fmt.Sprintf(`{"lang":"fr","reference":11,"mode":"now","preset":%d}`, low.ID))
	if job.Preset != ai.PresetLowCost || job.Steps[ai.StepReview].Model != "" {
		t.Errorf("job = %+v", job)
	}
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/translate", `{"lang":"fr","reference":11,"preset":999}`); r.Code != http.StatusNotFound {
		t.Errorf("translate with an unknown preset = %d %s", r.Code, r.Body)
	}
	// Back to the default.
	e.do(http.MethodPut, "/api/items/101/ai-preset", `{"preset_id":0}`).decode(t, &item)
	if item.OwnPresetID != 0 {
		t.Errorf("item preset reset = %+v", item)
	}
}

func TestPresetOwner(t *testing.T) {
	t.Parallel()
	show := &checks.Ref{RatingKey: "10", Title: "A Show"}
	for _, c := range []struct {
		d    checks.ItemDetail
		want string
	}{
		{checks.ItemDetail{RatingKey: "12", Type: "episode", Show: show}, "10"},
		{checks.ItemDetail{RatingKey: "11", Type: "season", Parent: show}, "10"},
		{checks.ItemDetail{RatingKey: "10", Type: "show"}, "10"},
		{checks.ItemDetail{RatingKey: "101", Type: "movie"}, "101"},
	} {
		if got, _, _ := presetOwner(c.d); got != c.want {
			t.Errorf("owner of %s = %s, want %s", c.d.Type, got, c.want)
		}
	}
}
