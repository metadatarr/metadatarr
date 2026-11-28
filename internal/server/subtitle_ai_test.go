package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
)

// fakeSubtitleModel translates batches ("FR <text>") and, for a match check,
// flags the pairs whose subtitle starts with "Wrong".
func fakeSubtitleModel(req ai.ChatRequest) aitest.Answer {
	user := req.Messages[1].Content
	if strings.HasPrefix(req.Messages[0].Content, "You check") {
		var pairs []struct {
			N        int    `json:"n"`
			Subtitle string `json:"subtitle"`
		}
		_ = json.Unmarshal([]byte(user), &pairs)
		bad := []int{}
		for _, p := range pairs {
			if strings.HasPrefix(p.Subtitle, "Wrong") {
				bad = append(bad, p.N)
			}
		}
		b, _ := json.Marshal(map[string]any{"mismatch": bad})
		return aitest.Answer{Text: string(b), Cost: 0.002}
	}
	var body struct {
		Translate []struct {
			N    int    `json:"n"`
			Text string `json:"text"`
		} `json:"translate"`
	}
	_ = json.Unmarshal([]byte(user[strings.Index(user, "{"):]), &body)
	out := map[string]string{}
	for _, c := range body.Translate {
		out[fmt.Sprint(c.N)] = "FR " + c.Text
	}
	b, _ := json.Marshal(out)
	return aitest.Answer{Text: string(b), Cost: 0.01}
}

func TestSubtitleStudioAI(t *testing.T) {
	e := configured(t)
	seedSubtitles(e) // The Matrix (101): English sidecar 11 with 300 cues, French library
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999,
		Guids: []plex.GUID{{ID: "tmdb://603"}},
		Media: []plex.Media{{ID: 401, Part: []plex.Part{{ID: 501, Stream: []plex.Stream{
			{ID: 11, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/11"},
		}}}}}})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 603, Title: "The Matrix", Year: 1999, Language: "en",
		Translations: []tmdb.Translation{{Language: "en", Overview: "A hacker learns the truth."}},
		Characters:   []string{"Neo", "Morpheus (voice)", "Trinity", "Neo"}})
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","openrouter_api_key":"sk-or-key"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	e.ai.Reply = fakeSubtitleModel

	// Estimate: no model call.
	var est struct {
		Estimate      ai.SubtitleEstimate `json:"estimate"`
		ReferenceID   int                 `json:"reference_id"`
		ReferenceLang string              `json:"reference_lang"`
	}
	r := e.do(http.MethodGet, "/api/items/101/subtitles/translate?lang=fr", "")
	r.decode(t, &est)
	if r.Code != http.StatusOK || est.ReferenceID != 11 || est.ReferenceLang != "en" || est.Estimate.Cues != 300 ||
		est.Estimate.Batches != 6 || est.Estimate.Cost <= 0 || len(e.ai.Chats()) != 0 {
		t.Fatalf("estimate = %d %+v, chats %d", r.Code, est, len(e.ai.Chats()))
	}

	// Translate: a draft with the reference's timing, labelled as AI.
	var tr struct {
		draftResponse
		AI ai.SubtitleTranslation `json:"ai"`
	}
	r = e.do(http.MethodPost, "/api/items/101/subtitles/translate", `{"lang":"fr","reference":11}`)
	r.decode(t, &tr)
	d := tr.Draft
	if r.Code != http.StatusCreated || d.Source != "AI translation (google/gemini-2.5-flash) of track #11" ||
		len(d.Cues) != 300 || d.Cues[7].Text != "FR Hello" || d.Cues[7].Start != d.Reference[7].Start ||
		d.Cues[7].End != d.Reference[7].End || tr.Analysis.Score != 100 || tr.AI.Cost < 0.059 {
		t.Fatalf("translate = %d source %q score %d ai %+v", r.Code, d.Source, tr.Analysis.Score, tr.AI)
	}
	sys := e.ai.Chats()[0].Messages[0].Content
	for _, want := range []string{"Main characters: Neo, Morpheus, Trinity\n", "Synopsis: A hacker learns the truth.", "no-break space"} {
		if !strings.Contains(sys, want) {
			t.Errorf("prompt lacks %q:\n%s", want, sys)
		}
	}
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/drafts/"+d.ID+"/save", `{}`); r.Code != http.StatusOK {
		t.Fatalf("save = %d %s", r.Code, r.Body)
	}
	if w := strings.Join(e.pms.Writes(), "\n"); !strings.Contains(w, "title=The+Matrix+%28AI%29.fr.srt") {
		t.Errorf("AI draft not labelled in Plex:\n%s", w)
	}
	// Translating again reads the cache.
	n := len(e.ai.Chats())
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/translate", `{"lang":"fr","reference":11}`); r.Code != http.StatusCreated || len(e.ai.Chats()) != n {
		t.Errorf("second translation = %d, chats %d → %d", r.Code, n, len(e.ai.Chats()))
	}

	// Match check: an uploaded subtitle whose lines 100-119 are another film's.
	cues := track(1, 300, 0, "")
	for i := range cues {
		cues[i].Text = fmt.Sprintf("Ligne %d", i)
		if i >= 100 && i < 120 {
			cues[i].Text = fmt.Sprintf("Wrong %d", i)
		}
	}
	r = e.uploadDraft(subtitles.FormatSRT(cues), map[string]string{"lang": "fr"})
	var up draftResponse
	r.decode(t, &up)
	var m struct {
		draftResponse
		Match struct {
			Checked    int `json:"checked"`
			Mismatches int `json:"mismatches"`
		} `json:"match"`
	}
	r = e.do(http.MethodPost, "/api/items/101/subtitles/drafts/"+up.Draft.ID+"/match", "")
	r.decode(t, &m)
	if r.Code != http.StatusOK || m.Match.Checked != ai.MatchSample || m.Match.Mismatches == 0 ||
		m.Analysis.Issues[subtitles.IssueMeaning] != m.Match.Mismatches {
		t.Fatalf("match = %d %+v issues %v", r.Code, m.Match, m.Analysis.Issues)
	}
	for i, c := range m.Analysis.Cues {
		flagged := slices.Contains(c.Issues, subtitles.IssueMeaning)
		if flagged && !strings.HasPrefix(m.Draft.Cues[i].Text, "Wrong") {
			t.Errorf("cue %d %q flagged", i, m.Draft.Cues[i].Text)
		}
	}
	// The flags stay with the draft; an edited line loses its flag.
	var again draftResponse
	e.do(http.MethodGet, "/api/items/101/subtitles/drafts/"+up.Draft.ID, "").decode(t, &again)
	if again.Analysis.Issues[subtitles.IssueMeaning] != m.Match.Mismatches || again.Draft.AICheckedAt == "" {
		t.Errorf("reloaded flags = %v", again.Analysis.Issues)
	}
	edited := again.Draft.Cues
	for i := range edited {
		if strings.HasPrefix(edited[i].Text, "Wrong") {
			edited[i].Text = "Corrigé"
		}
	}
	body, _ := json.Marshal(map[string]any{"cues": edited})
	var after draftResponse
	e.do(http.MethodPatch, "/api/items/101/subtitles/drafts/"+up.Draft.ID, string(body)).decode(t, &after)
	if after.Analysis.Issues[subtitles.IssueMeaning] != 0 {
		t.Errorf("flags after edit = %v", after.Analysis.Issues)
	}
}

func TestSubtitleStudioAIWithoutKey(t *testing.T) {
	e := configured(t)
	seedSubtitles(e)
	e.scanAll()
	if r := e.do(http.MethodGet, "/api/items/101/subtitles/translate?lang=fr", ""); r.Code != http.StatusConflict ||
		!strings.Contains(r.Body, "OpenRouter") {
		t.Errorf("estimate without key = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/translate", `{"lang":"fr"}`); r.Code != http.StatusConflict {
		t.Errorf("translate without key = %d %s", r.Code, r.Body)
	}
}

// A roll-up caption reference (a cue per word) is merged into whole lines
// before it is estimated and translated (#20).
func TestSubtitleTranslateRollUp(t *testing.T) {
	e := configured(t)
	seedSubtitles(e)
	var cues []subtitles.Cue
	at, prev := 1000, ""
	for k := range 60 {
		words := strings.Fields(fmt.Sprintf("line %d goes here", k))
		for w := range words {
			text := strings.Join(words[:w+1], " ")
			if prev != "" {
				text = prev + "\n" + text
			}
			d := 40
			if w == len(words)-1 {
				d = 900 // the full line stays up
			}
			cues = append(cues, subtitles.Cue{Start: at, End: at + d, Text: text})
			at += d
		}
		prev = strings.Join(words, " ")
	}
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(cues)))
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key"}`)
	e.scanAll()
	e.ai.Reply = fakeSubtitleModel

	var est struct {
		Estimate   ai.SubtitleEstimate `json:"estimate"`
		MergedFrom int                 `json:"merged_from"`
	}
	r := e.do(http.MethodGet, "/api/items/101/subtitles/translate?lang=fr&reference=11", "")
	r.decode(t, &est)
	if r.Code != http.StatusOK || est.MergedFrom != 240 || est.Estimate.Cues != 60 || est.Estimate.Batches != 2 {
		t.Fatalf("estimate = %d %+v", r.Code, est)
	}
	var tr struct {
		draftResponse
		MergedFrom int `json:"merged_from"`
	}
	r = e.do(http.MethodPost, "/api/items/101/subtitles/translate", `{"lang":"fr","reference":11}`)
	r.decode(t, &tr)
	c := tr.Draft.Cues
	if r.Code != http.StatusCreated || tr.MergedFrom != 240 || len(c) != 60 || c[1].Text != "FR line 1 goes here" ||
		c[1].Start != cues[4].Start || c[1].End != cues[7].End || len(tr.Draft.Reference) != 240 {
		t.Fatalf("translate = %d merged %d, %d cues, cue 1 %+v", r.Code, tr.MergedFrom, len(c), c[min(1, len(c)-1)])
	}
}

// Song lyrics (♪, also wrapped over several cues) are kept as they are: never
// sent to the model, nor counted in the estimate (#20).
func TestSubtitleTranslateKeepsLyrics(t *testing.T) {
	e := configured(t)
	seedSubtitles(e)
	var cues []subtitles.Cue
	for k := range 20 {
		at := 1000 + k*4000
		texts := []string{fmt.Sprintf("Hello number %d", k), "♪ SING A LONG SONG AND", fmt.Sprintf("ALONG WITH ME %d ♪", k)}
		for j, x := range texts {
			cues = append(cues, subtitles.Cue{Start: at + j*1200, End: at + j*1200 + 1000, Text: x})
		}
	}
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(cues)))
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key"}`)
	e.scanAll()
	e.ai.Reply = fakeSubtitleModel

	var est struct {
		Estimate ai.SubtitleEstimate `json:"estimate"`
		Lyrics   int                 `json:"lyrics"`
	}
	e.do(http.MethodGet, "/api/items/101/subtitles/translate?lang=fr&reference=11", "").decode(t, &est)
	if est.Lyrics != 40 || est.Estimate.Cues != 20 {
		t.Fatalf("estimate = %+v", est)
	}
	var tr draftResponse
	r := e.do(http.MethodPost, "/api/items/101/subtitles/translate", `{"lang":"fr","reference":11}`)
	r.decode(t, &tr)
	c := tr.Draft.Cues
	if r.Code != http.StatusCreated || len(c) != 60 || c[0].Text != "FR Hello number 0" ||
		c[1].Text != "♪ SING A LONG SONG AND" || c[2].Text != "ALONG WITH ME 0 ♪" || c[3].Text != "FR Hello number 1" {
		t.Fatalf("translate = %d %d cues %q", r.Code, len(c), []string{c[0].Text, c[1].Text, c[2].Text, c[3].Text})
	}
	for _, ch := range e.ai.Chats() {
		if strings.Contains(ch.Messages[1].Content, "SING") || strings.Contains(ch.Messages[1].Content, "ALONG") {
			t.Fatalf("lyrics sent to the model: %.200s", ch.Messages[1].Content)
		}
	}
}
