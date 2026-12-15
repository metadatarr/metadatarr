package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
)

// fakeSubtitleModel plays the translation pipeline (aitest.Translator:
// "FR <text>") and, for a match check, flags the pairs whose subtitle starts
// with "Wrong".
func fakeSubtitleModel(req ai.ChatRequest) aitest.Answer {
	if strings.HasPrefix(req.Messages[0].Content, "Subtitle check.") {
		return fakeAICheck(req)
	}
	if strings.HasPrefix(req.Messages[0].Content, "You check") {
		var pairs []struct {
			N        int    `json:"n"`
			Subtitle string `json:"subtitle"`
		}
		_ = json.Unmarshal([]byte(req.Messages[1].Content), &pairs)
		bad := []int{}
		for _, p := range pairs {
			if strings.HasPrefix(p.Subtitle, "Wrong") {
				bad = append(bad, p.N)
			}
		}
		b, _ := json.Marshal(map[string]any{"mismatch": bad})
		return aitest.Answer{Text: string(b), Cost: 0.002}
	}
	return (&aitest.Translator{Cost: 0.01}).Reply(req)
}

type estimateResponse struct {
	Estimate      ai.JobEstimate `json:"estimate"`
	ReferenceID   int            `json:"reference_id"`
	ReferenceLang string         `json:"reference_lang"`
	MergedFrom    int            `json:"merged_from"`
	Lyrics        int            `json:"lyrics"`
	Mode          string         `json:"mode"`
}

// translate starts a "now" translation job and waits for its draft.
func (e *testEnv) translate(body string) (ai.Job, draftResponse) {
	e.t.Helper()
	var started struct {
		Job ai.Job `json:"job"`
	}
	r := e.do(http.MethodPost, "/api/items/101/subtitles/translate", body)
	r.decode(e.t, &started)
	if r.Code != http.StatusAccepted {
		e.t.Fatalf("translate = %d %s", r.Code, r.Body)
	}
	var got struct {
		Job ai.Job `json:"job"`
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		e.do(http.MethodGet, fmt.Sprintf("/api/jobs/%d", started.Job.ID), "").decode(e.t, &got)
		if got.Job.State != ai.JobRunning {
			break
		}
	}
	if got.Job.State != ai.JobReady {
		e.t.Fatalf("job = %s %q %v", got.Job.State, got.Job.Error, got.Job.Log)
	}
	var d draftResponse
	e.do(http.MethodGet, "/api/items/101/subtitles/drafts/"+got.Job.DraftID, "").decode(e.t, &d)
	return got.Job, d
}

func TestSubtitleStudioAI(t *testing.T) {
	t.Parallel()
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
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	e.ai.Reply = fakeSubtitleModel

	// Estimate: no model call.
	var est estimateResponse
	r := e.do(http.MethodGet, "/api/items/101/subtitles/translate?lang=fr", "")
	r.decode(t, &est)
	if r.Code != http.StatusOK || est.ReferenceID != 11 || est.ReferenceLang != "en" || est.Estimate.Sent != 300 ||
		len(est.Estimate.Steps) != 4 || est.Estimate.Cost <= 0 || len(e.ai.Chats()) != 0 {
		t.Fatalf("estimate = %d %+v, chats %d", r.Code, est, len(e.ai.Chats()))
	}
	// The default mode is the Batch API, unless the item's preset runs at once (#102, #180).
	if est.Mode != ai.ModeBatch {
		t.Errorf("default mode = %q, want batch", est.Mode)
	}
	var presets struct {
		Presets []ai.Preset `json:"presets"`
	}
	e.do(http.MethodGet, "/api/ai/presets", "").decode(t, &presets)
	var balanced ai.Preset
	for _, p := range presets.Presets {
		if p.IsDefault {
			balanced = p
		}
	}
	balanced.Batch = false
	pbody, _ := json.Marshal(balanced)
	if r := e.do(http.MethodPut, fmt.Sprintf("/api/ai/presets/%d", balanced.ID), string(pbody)); r.Code != http.StatusOK {
		t.Fatalf("update preset = %d %s", r.Code, r.Body)
	}
	e.do(http.MethodGet, "/api/items/101/subtitles/translate?lang=fr", "").decode(t, &est)
	if est.Mode != ai.ModeNow {
		t.Errorf("mode with the preset's Batch API off = %q, want now", est.Mode)
	}

	// Translate: a job, then a draft with the reference's timing, labelled as AI.
	job, tr := e.translate(`{"lang":"fr","reference":11,"mode":"now"}`)
	d := tr.Draft
	if !strings.HasPrefix(d.Source, "AI translation (google/gemini-3.1-flash-lite) of track #11, job #") ||
		len(d.Cues) != 300 || d.Cues[7].Text != "FR Hello" || d.Cues[7].Start != d.Reference[7].Start ||
		d.Cues[7].End != d.Reference[7].End || tr.Analysis.Score != 100 || job.Cost < 0.03 || job.Title != "The Matrix (1999)" {
		t.Fatalf("translate: source %q score %d job %s cost %v", d.Source, tr.Analysis.Score, job.Title, job.Cost)
	}
	sys := e.ai.Chats()[0].Messages[0].Content
	for _, want := range []string{"Main characters: Neo, Morpheus, Trinity\n", "Synopsis: A hacker learns the truth.", "no-break space"} {
		if !strings.Contains(sys, want) {
			t.Errorf("prompt lacks %q:\n%s", want, sys)
		}
	}
	// The overview shows the draft as ready to apply, with its score.
	var o struct {
		Items []struct {
			State string          `json:"state"`
			Work  *subtitles.Work `json:"work"`
		} `json:"items"`
	}
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	if len(o.Items) != 1 || o.Items[0].State != subtitles.StateReady || o.Items[0].Work == nil ||
		o.Items[0].Work.Kind != subtitles.WorkAI || o.Items[0].Work.JobID != job.ID || o.Items[0].Work.DraftID != d.ID ||
		o.Items[0].Work.Score != 100 {
		t.Errorf("overview with an AI draft = %+v", o.Items)
	}
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/drafts/"+d.ID+"/save", `{}`); r.Code != http.StatusOK {
		t.Fatalf("save = %d %s", r.Code, r.Body)
	}
	if w := strings.Join(e.pms.Writes(), "\n"); !strings.Contains(w, "title=The+Matrix+%28AI%29.fr.srt") {
		t.Errorf("AI draft not labelled in Plex:\n%s", w)
	}
	// Translating again reads the cache: the only chat is its AI check (#158).
	n := len(e.ai.Chats())
	if j, _ := e.translate(`{"lang":"fr","reference":11,"mode":"now"}`); len(e.ai.Chats()) != n+1 || j.Cost != 0 {
		t.Errorf("second translation: chats %d → %d, cost %v", n, len(e.ai.Chats()), j.Cost)
	}
	// The second translation's draft is ready; a third one applied supersedes it.
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	if o.Items[0].State != subtitles.StateReady {
		t.Errorf("with an unapplied draft: %s", o.Items[0].State)
	}
	_, tr3 := e.translate(`{"lang":"fr","reference":11,"mode":"now"}`)
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/drafts/"+tr3.Draft.ID+"/save", `{}`); r.Code != http.StatusOK {
		t.Fatalf("save the third draft = %d %s", r.Code, r.Body)
	}
	o.Items = nil
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	if o.Items[0].State == subtitles.StateReady || o.Items[0].Work != nil {
		t.Errorf("an older draft is still ready after a newer one was applied: %s %+v", o.Items[0].State, o.Items[0].Work)
	}
	// The Jobs page lists both, and the job's detail has its requests.
	var list struct {
		Jobs    []ai.Job `json:"jobs"`
		Running int      `json:"running"`
		Balance *float64 `json:"balance"`
	}
	e.do(http.MethodGet, "/api/jobs", "").decode(t, &list)
	if len(list.Jobs) != 3 || list.Running != 0 || list.Balance == nil || *list.Balance != 7.5 {
		t.Errorf("jobs = %+v", list)
	}
	var detail struct {
		Requests []ai.JobRequest `json:"requests"`
		Prefix   string          `json:"prefix"`
	}
	e.do(http.MethodGet, fmt.Sprintf("/api/jobs/%d", job.ID), "").decode(t, &detail)
	if len(detail.Requests) < 3 || !strings.Contains(detail.Prefix, "1|Hello") {
		t.Errorf("detail: %d requests, prefix %.80q", len(detail.Requests), detail.Prefix)
	}
	if r := e.do(http.MethodGet, "/api/jobs/999", ""); r.Code != http.StatusNotFound {
		t.Errorf("unknown job = %d", r.Code)
	}
	// The OpenRouter calls (#199): on the detail, on each row of the list, and on
	// the page of the jobs one plan started (which asks OpenRouter nothing).
	var calls struct {
		Calls ai.JobCalls `json:"calls"`
	}
	e.do(http.MethodGet, fmt.Sprintf("/api/jobs/%d", job.ID), "").decode(t, &calls)
	if calls.Calls.Done < 3 || calls.Calls.Requests != calls.Calls.Done || len(calls.Calls.Steps) != 4 || calls.Calls.EndedAt == "" {
		t.Errorf("detail calls = %+v", calls.Calls)
	}
	var rows struct {
		Jobs []struct {
			ID    int64           `json:"id"`
			Batch string          `json:"batch"`
			Calls *ai.CallSummary `json:"calls"`
		} `json:"jobs"`
	}
	e.do(http.MethodGet, "/api/jobs", "").decode(t, &rows)
	for _, j := range rows.Jobs {
		if j.ID == job.ID && (j.Calls == nil || j.Calls.Done != calls.Calls.Done) {
			t.Errorf("list calls of #%d = %+v", j.ID, j.Calls)
		}
	}
	// Two jobs started from one plan (#157).
	if _, err := e.db.ExecContext(context.Background(), `UPDATE ai_jobs SET batch = 'plan-1' WHERE id IN (?, ?)`, job.ID, rows.Jobs[0].ID); err != nil {
		t.Fatal(err)
	}
	if b := "plan-1"; b != "" {
		var group struct {
			Jobs  []ai.Job    `json:"jobs"`
			Calls ai.JobCalls `json:"calls"`
		}
		credits := e.ai.CreditReads()
		e.do(http.MethodGet, "/api/jobs/batch/"+b, "").decode(t, &group)
		if len(group.Jobs) != 2 || group.Calls.Requests == 0 || e.ai.CreditReads() != credits {
			t.Errorf("group = %d jobs, %+v (balance read %d times)", len(group.Jobs), group.Calls, e.ai.CreditReads()-credits)
		}
	}
	var none struct {
		Jobs []ai.Job `json:"jobs"`
	}
	if r := e.do(http.MethodGet, "/api/jobs/batch/none", ""); r.Code != http.StatusOK {
		t.Errorf("unknown group = %d", r.Code)
	} else if r.decode(t, &none); len(none.Jobs) != 0 {
		t.Errorf("unknown group jobs = %+v", none.Jobs)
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
	t.Parallel()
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
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/translate", `{"lang":"fr","mode":"later"}`); r.Code != http.StatusBadRequest {
		t.Errorf("bad mode = %d %s", r.Code, r.Body)
	}
}

// A roll-up caption reference (a cue per word) is merged into whole lines
// before it is estimated and translated (#20).
func TestSubtitleTranslateRollUp(t *testing.T) {
	t.Parallel()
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
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	e.scanAll()
	e.ai.Reply = fakeSubtitleModel

	var est estimateResponse
	r := e.do(http.MethodGet, "/api/items/101/subtitles/translate?lang=fr&reference=11", "")
	r.decode(t, &est)
	if r.Code != http.StatusOK || est.MergedFrom != 240 || est.Estimate.Sent != 60 {
		t.Fatalf("estimate = %d %+v", r.Code, est)
	}
	_, tr := e.translate(`{"lang":"fr","reference":11,"mode":"now"}`)
	c := tr.Draft.Cues
	if len(c) != 60 || c[1].Text != "FR line 1 goes here" || c[1].Start != cues[4].Start || c[1].End != cues[7].End ||
		len(tr.Draft.Reference) != 240 {
		t.Fatalf("translate: %d cues, cue 1 %+v", len(c), c[min(1, len(c)-1)])
	}
}

// Song lyrics (♪, also wrapped over several cues) are kept as they are: never
// sent to the model, nor counted in the estimate (#20).
func TestSubtitleTranslateKeepsLyrics(t *testing.T) {
	t.Parallel()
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
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	e.scanAll()
	e.ai.Reply = fakeSubtitleModel

	var est estimateResponse
	e.do(http.MethodGet, "/api/items/101/subtitles/translate?lang=fr&reference=11", "").decode(t, &est)
	if est.Lyrics != 40 || est.Estimate.Sent != 20 {
		t.Fatalf("estimate = %+v", est)
	}
	_, tr := e.translate(`{"lang":"fr","reference":11,"mode":"now"}`)
	c := tr.Draft.Cues
	if len(c) != 60 || c[0].Text != "FR Hello number 0" || c[1].Text != "♪ SING A LONG SONG AND" ||
		c[2].Text != "ALONG WITH ME 0 ♪" || c[3].Text != "FR Hello number 1" {
		t.Fatalf("translate: %d cues %q", len(c), []string{c[0].Text, c[1].Text, c[2].Text, c[3].Text})
	}
	for _, ch := range e.ai.Chats() {
		if strings.HasPrefix(ch.Messages[0].Content, "Subtitle check.") {
			continue // the AI check of the finished draft (#158) reads its lines
		}
		for _, m := range ch.Messages {
			if strings.Contains(m.Content, "SING") || strings.Contains(m.Content, "ALONG") {
				t.Fatalf("lyrics sent to the model: %.200s", m.Content)
			}
		}
	}
}

// The review of an AI translation (#98) maps the job's corrections onto the
// draft's lines, lyrics (not sent) counted.
func TestSubtitleDraftReview(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedSubtitles(e)
	var cues []subtitles.Cue
	for k := range 20 {
		at := 1000 + k*4000
		text := fmt.Sprintf("Hello number %d", k)
		if k == 5 {
			text = "Welcome to the Matrix"
		}
		cues = append(cues, subtitles.Cue{Start: at, End: at + 1000, Text: text},
			subtitles.Cue{Start: at + 1200, End: at + 2200, Text: "♪ LA LA LA ♪"})
	}
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(cues)))
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	e.scanAll()
	e.ai.Reply = fakeSubtitleModel
	job, tr := e.translate(`{"lang":"fr","reference":11,"mode":"now"}`)

	var rev struct {
		JobID       int64             `json:"job_id"`
		Bible       string            `json:"bible"`
		Lyrics      int               `json:"lyrics"`
		Models      map[string]string `json:"models"`
		Corrections []struct {
			Cue          int
			Step, Before string
			After        string
		} `json:"corrections"`
	}
	r := e.do(http.MethodGet, "/api/items/101/subtitles/drafts/"+tr.Draft.ID+"/ai", "")
	r.decode(t, &rev)
	if r.Code != http.StatusOK || rev.JobID != job.ID || rev.Lyrics != 20 || !strings.Contains(rev.Bible, "Matrice") || len(rev.Models) == 0 {
		t.Fatalf("review = %d %+v", r.Code, rev)
	}
	if len(rev.Corrections) != 1 || rev.Corrections[0].Cue != 10 || !strings.Contains(rev.Corrections[0].After, "Matrice") ||
		!strings.Contains(tr.Draft.Cues[10].Text, "Matrice") {
		t.Errorf("corrections = %+v (cue 10: %q)", rev.Corrections, tr.Draft.Cues[10].Text)
	}
	// A draft that is not an AI translation.
	var up draftResponse
	e.uploadDraft(subtitles.FormatSRT(cues), map[string]string{"lang": "fr"}).decode(t, &up)
	if up.Draft.ID == "" {
		t.Fatal("upload made no draft")
	}
	if r := e.do(http.MethodGet, "/api/items/101/subtitles/drafts/"+up.Draft.ID+"/ai", ""); r.Code != http.StatusNotFound {
		t.Errorf("upload's review = %d %s", r.Code, r.Body)
	}
}

// #119: a translation started with auto_write goes to Plex on its own when it
// passes the AI checks; without it, or below the minimum, it waits for review.
func TestSubtitleTranslateAutoWrite(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedSubtitles(e)
	var cues []subtitles.Cue
	for k := range 20 {
		at := 1000 + k*4000
		cues = append(cues, subtitles.Cue{Start: at, End: at + 2000, Text: fmt.Sprintf("Where is number %d going?", k)})
	}
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(cues)))
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	e.scanAll()
	e.ai.Reply = fakeSubtitleModel

	_, tr := e.translate(`{"lang":"fr","reference":11,"mode":"now"}`)
	if tr.Draft.SavedAt != "" || len(e.pms.Writes()) != 0 {
		t.Fatalf("without auto_write: saved %q, writes %v", tr.Draft.SavedAt, e.pms.Writes())
	}

	_, tr = e.translate(`{"lang":"fr","reference":11,"mode":"now","regenerate":true,"auto_write":true}`)
	if tr.Draft.SavedAt == "" || tr.Draft.WrittenBy != subtitles.WrittenByAIChecks || tr.Draft.AIScore < 85 {
		t.Errorf("auto_write: %+v", tr.Draft)
	}
	if w := strings.Join(e.pms.Writes(), "\n"); !strings.Contains(w, "POST /library/metadata/101/subtitles") {
		t.Errorf("writes = %s", w)
	}
}

// #138: a finished translation says where its subtitle is: uploaded (by the
// AI checks or by you), in review (with why, when auto_write held it back) or
// discarded; the Jobs list filters on it.
func TestJobOutcome(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedSubtitles(e)
	var cues []subtitles.Cue
	for k := range 20 {
		at := 1000 + k*4000
		cues = append(cues, subtitles.Cue{Start: at, End: at + 2000, Text: fmt.Sprintf("Where is number %d going?", k)})
	}
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(cues)))
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	e.scanAll()
	e.ai.Reply = fakeSubtitleModel

	type view struct {
		ID          int64        `json:"id"`
		Outcome     string       `json:"outcome"`
		WrittenBy   string       `json:"written_by"`
		AIScore     int          `json:"ai_score"`
		AutoWrite   bool         `json:"auto_write"`
		ChecksScore *int         `json:"checks_score"`
		ChecksMin   int          `json:"checks_min"`
		Held        string       `json:"held"`
		Log         []ai.LogLine `json:"log"`
	}
	detail := func(id int64) view {
		var got struct {
			Job view `json:"job"`
		}
		e.do(http.MethodGet, fmt.Sprintf("/api/jobs/%d", id), "").decode(t, &got)
		return got.Job
	}
	list := func(state string) map[int64]string {
		var got struct {
			Jobs []view `json:"jobs"`
		}
		r := e.do(http.MethodGet, "/api/jobs?state="+state, "")
		if r.Code != http.StatusOK {
			t.Fatalf("jobs?state=%s = %d %s", state, r.Code, r.Body)
		}
		r.decode(t, &got)
		out := map[int64]string{}
		for _, j := range got.Jobs {
			out[j.ID] = j.Outcome
		}
		return out
	}

	manual, _ := e.translate(`{"lang":"fr","reference":11,"mode":"now"}`)
	if v := detail(manual.ID); v.Outcome != "in_review" || v.AutoWrite || v.Held != "" || v.ChecksScore == nil {
		t.Errorf("without auto_write: %+v", v)
	}

	auto, _ := e.translate(`{"lang":"fr","reference":11,"mode":"now","regenerate":true,"auto_write":true}`)
	v := detail(auto.ID)
	if v.Outcome != "uploaded" || v.WrittenBy != subtitles.WrittenByAIChecks || v.AIScore < 85 || !v.AutoWrite {
		t.Errorf("auto_write: %+v", v)
	}
	if last := v.Log[len(v.Log)-1].Msg; !strings.HasPrefix(last, "written to Plex: AI checks ") {
		t.Errorf("last log line = %q", last)
	}
	if got := list("uploaded"); got[auto.ID] != "uploaded" || len(got) != 1 {
		t.Errorf("uploaded filter = %v", got)
	}
	if got := list("in_review"); got[manual.ID] != "in_review" || len(got) != 1 {
		t.Errorf("in_review filter = %v", got)
	}

	// Held back: the AI check finds only a partial match, which caps the
	// score under the minimum (#158: the same score as a download).
	e.ai.Reply = func(req ai.ChatRequest) aitest.Answer {
		if strings.HasPrefix(req.Messages[0].Content, "Subtitle check.") {
			return aitest.Answer{Text: `{"verdict":"partial","confidence":0.9,"reason":"Some lines differ.","bad":[3]}`, Cost: 0.001}
		}
		return fakeSubtitleModel(req)
	}
	held, _ := e.translate(`{"lang":"fr","reference":11,"mode":"now","regenerate":true,"auto_write":true}`)
	if hv := detail(held.ID); hv.Outcome != "in_review" || !strings.HasPrefix(hv.Held, "left for review: AI checks ") ||
		hv.ChecksScore == nil || *hv.ChecksScore >= hv.ChecksMin {
		t.Errorf("held: %+v", hv)
	}
	// #203: a check that never answers (cut off twice) holds the draft with
	// its reason, not as a score of 0.
	e.ai.Reply = func(req ai.ChatRequest) aitest.Answer {
		if strings.HasPrefix(req.Messages[0].Content, "Subtitle check.") {
			return aitest.Answer{FinishReason: "length"}
		}
		return fakeSubtitleModel(req)
	}
	failed, _ := e.translate(`{"lang":"fr","reference":11,"mode":"now","regenerate":true,"auto_write":true}`)
	if fv := detail(failed.ID); fv.Outcome != "in_review" || fv.ChecksScore != nil ||
		!strings.HasPrefix(fv.Log[len(fv.Log)-1].Msg, "left for review: no AI checks score (AI checks failed: ") {
		t.Errorf("check failed: %+v", fv)
	}
	e.ai.Reply = fakeSubtitleModel

	// Written by you from Review, then a rejected draft.
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/drafts/"+manual.DraftID+"/save", `{"select":true}`); r.Code != http.StatusOK {
		t.Fatalf("save = %d %s", r.Code, r.Body)
	}
	if v := detail(manual.ID); v.Outcome != "uploaded" || v.WrittenBy != subtitles.WrittenByYou || v.AIScore != 0 {
		t.Errorf("written by you: %+v", v)
	}
	other, _ := e.translate(`{"lang":"fr","reference":11,"mode":"now","regenerate":true}`)
	e.do(http.MethodDelete, "/api/items/101/subtitles/drafts/"+other.DraftID, "")
	if v := detail(other.ID); v.Outcome != "discarded" {
		t.Errorf("rejected: %+v", v)
	}
	if r := e.do(http.MethodGet, "/api/jobs?state=done", ""); r.Code != http.StatusBadRequest {
		t.Errorf("unknown state = %d", r.Code)
	}
}

// #203: translations held before the fix by an AI check that never answered
// (logged as "AI checks 0 < 85", no score) are checked again once at start-up,
// and written to Plex when they reach the minimum.
func TestRecheckHeldTranslations(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedSubtitles(e)
	var cues []subtitles.Cue
	for k := range 20 {
		at := 1000 + k*4000
		cues = append(cues, subtitles.Cue{Start: at, End: at + 2000, Text: fmt.Sprintf("Where is number %d going?", k)})
	}
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(cues)))
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	e.scanAll()
	e.ai.Reply = func(req ai.ChatRequest) aitest.Answer {
		if strings.HasPrefix(req.Messages[0].Content, "Subtitle check.") {
			return aitest.Answer{FinishReason: "length"}
		}
		return fakeSubtitleModel(req)
	}
	held, _ := e.translate(`{"lang":"fr","reference":11,"mode":"now","auto_write":true}`)
	manual, _ := e.translate(`{"lang":"fr","reference":11,"mode":"now","regenerate":true}`)
	ctx := context.Background()
	for _, id := range []int64{held.ID, manual.ID} { // as v0.60 logged it
		if err := e.deps.AI.AddJobLog(ctx, id, "left for review: AI checks 0 < 85"); err != nil {
			t.Fatal(err)
		}
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Fatalf("writes before the restart: %v", w)
	}
	e.ai.Reply = fakeSubtitleModel

	srv := httptest.NewServer(New(testUI(), e.deps))
	t.Cleanup(srv.Close)
	e.srv = srv
	last := func(id int64) string {
		var got struct {
			Job struct {
				Outcome string       `json:"outcome"`
				Log     []ai.LogLine `json:"log"`
			} `json:"job"`
		}
		e.do(http.MethodGet, fmt.Sprintf("/api/jobs/%d", id), "").decode(t, &got)
		return got.Job.Outcome + " | " + got.Job.Log[len(got.Job.Log)-1].Msg
	}
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(last(held.ID), "checked again") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := last(held.ID); !strings.HasPrefix(got, "uploaded | checked again (#203): written to Plex: AI checks ") {
		t.Fatalf("held job = %q", got)
	}
	if got := last(manual.ID); got != "in_review | left for review: AI checks 0 < 85" {
		t.Errorf("a job without auto_write = %q", got)
	}
	if w := strings.Join(e.pms.Writes(), "\n"); strings.Count(w, "POST /library/metadata/101/subtitles") != 1 {
		t.Errorf("writes = %s", w)
	}
}
