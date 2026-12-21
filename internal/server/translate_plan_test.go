package server

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// planEnv is a configured server with The Matrix (101) and a model that
// translates.
func planEnv(t *testing.T) *testEnv {
	t.Helper()
	e := configured(t)
	seedSubtitles(e)
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	e.scanAll()
	e.ai.Reply = fakeSubtitleModel
	return e
}

func (e *testEnv) plan(id string) planViewOut {
	e.t.Helper()
	var v planViewOut
	if r := e.do(http.MethodGet, "/api/subtitles/translate/plans/"+id, ""); r.Code != http.StatusOK {
		e.t.Fatalf("get plan = %d %s", r.Code, r.Body)
	} else {
		r.decode(e.t, &v)
	}
	return v
}

// waitPlan waits until the plan is in one of the states.
func (e *testEnv) waitPlan(id string, states ...string) planViewOut {
	e.t.Helper()
	var v planViewOut
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		v = e.plan(id)
		for _, s := range states {
			if v.State == s {
				return v
			}
		}
	}
	e.t.Fatalf("plan %s stays %q, want %v: %+v", id, v.State, states, v)
	return v
}

func TestTranslatePlan(t *testing.T) {
	t.Parallel()
	e := planEnv(t)
	body := `{"items":[{"rating_key":"101","lang":"fr"}]}`

	var p planViewOut
	r := e.do(http.MethodPost, "/api/subtitles/translate/plans", body)
	r.decode(t, &p)
	if r.Code != http.StatusAccepted || p.ID == "" || p.Items != 1 {
		t.Fatalf("create = %d %s", r.Code, r.Body)
	}
	p = e.waitPlan(p.ID, subtitles.PlanPriced)
	if p.Priced != 1 || len(p.Groups) != 1 || p.Groups[0].N != 1 || p.Total <= 0 || p.Groups[0].Cost != p.Total || len(e.ai.Chats()) != 0 {
		t.Fatalf("priced plan = %+v, chats %d", p, len(e.ai.Chats()))
	}

	// The reference read is kept (FR-003), and the same selection reopens the plan (FR-001).
	if _, ok, err := subtitles.NewStore(e.db).RefRead(context.Background(), "101", "fr", 11); err != nil || !ok {
		t.Errorf("reference read kept = %v, %v", ok, err)
	}
	var again planViewOut
	if r := e.do(http.MethodPost, "/api/subtitles/translate/plans", body); r.Code != http.StatusOK {
		t.Fatalf("same selection = %d %s", r.Code, r.Body)
	} else {
		r.decode(t, &again)
	}
	if again.ID != p.ID {
		t.Errorf("same selection: plan %s, want %s", again.ID, p.ID)
	}

	// The Jobs list shows the unstarted plan.
	var jobs struct {
		Plans []planViewOut `json:"plans"`
	}
	e.do(http.MethodGet, "/api/jobs", "").decode(t, &jobs)
	if len(jobs.Plans) != 1 || jobs.Plans[0].ID != p.ID {
		t.Errorf("jobs plans = %+v", jobs.Plans)
	}

	// A preset picked for the show or film reprices its group at once (FR-005).
	var presets struct {
		Presets []ai.Preset `json:"presets"`
	}
	e.do(http.MethodGet, "/api/ai/presets", "").decode(t, &presets)
	var other ai.Preset
	for _, pr := range presets.Presets {
		if pr.ID != p.Groups[0].PresetID {
			other = pr
		}
	}
	if other.ID == 0 {
		t.Skip("one preset only")
	}
	var patched planViewOut
	r = e.do(http.MethodPatch, "/api/subtitles/translate/plans/"+p.ID, fmt.Sprintf(`{"preset":{%q:%d}}`, p.Groups[0].Key, other.ID))
	r.decode(t, &patched)
	if r.Code != http.StatusOK || patched.Groups[0].PresetID != other.ID || !patched.Groups[0].Chosen {
		t.Fatalf("patch = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPatch, "/api/subtitles/translate/plans/"+p.ID, `{"preset":{"101":999999}}`); r.Code != http.StatusNotFound {
		t.Errorf("unknown preset = %d", r.Code)
	}

	// Start is one request: the server makes the jobs, in the plan's batch (FR-006).
	r = e.do(http.MethodPost, "/api/subtitles/translate/plans/"+p.ID+"/start", `{"review_all":true,"read_pgs":true}`)
	if r.Code != http.StatusAccepted {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	e.waitPlan(p.ID, subtitles.PlanStarted)
	var group struct {
		Jobs []ai.Job `json:"jobs"`
	}
	e.do(http.MethodGet, "/api/jobs/batch/"+p.ID, "").decode(t, &group)
	if len(group.Jobs) != 1 || group.Jobs[0].RatingKey != "101" || group.Jobs[0].Preset != other.Name {
		t.Fatalf("jobs of the plan = %+v", group.Jobs)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/translate/plans/"+p.ID+"/start", `{}`); r.Code != http.StatusConflict {
		t.Errorf("start twice = %d", r.Code)
	}
	if r := e.do(http.MethodDelete, "/api/subtitles/translate/plans/"+p.ID, ""); r.Code != http.StatusConflict {
		t.Errorf("discard a started plan = %d", r.Code)
	}
}

func TestTranslatePlanDiscardAndLeftOut(t *testing.T) {
	t.Parallel()
	e := planEnv(t)
	// 999 is no item: it is left out with its reason, the plan still prices 101.
	var p planViewOut
	e.do(http.MethodPost, "/api/subtitles/translate/plans", `{"items":[{"rating_key":"101","lang":"fr"},{"rating_key":"999","lang":"fr"}]}`).decode(t, &p)
	p = e.waitPlan(p.ID, subtitles.PlanPriced)
	if len(p.Skipped) != 1 || p.Priced != 2 || len(p.Groups) != 1 {
		t.Fatalf("plan = %+v", p)
	}
	if r := e.do(http.MethodDelete, "/api/subtitles/translate/plans/"+p.ID, ""); r.Code != http.StatusNoContent {
		t.Fatalf("discard = %d", r.Code)
	}
	if r := e.do(http.MethodGet, "/api/subtitles/translate/plans/"+p.ID, ""); r.Code != http.StatusNotFound {
		t.Errorf("discarded plan = %d", r.Code)
	}
	for _, bad := range []string{`{}`, `{"items":[]}`, `{"items":[{"rating_key":"1","lang":"fr"},{"rating_key":"2","lang":"es"}]}`, `{"items":[{"rating_key":"1","lang":"french"}]}`} {
		if r := e.do(http.MethodPost, "/api/subtitles/translate/plans", bad); r.Code != http.StatusBadRequest {
			t.Errorf("create %s = %d", bad, r.Code)
		}
	}
}

// Start while pricing waits for the prices: over the limit the plan stays
// priced and says so; under it the server starts the jobs (US4).
func TestTranslatePlanStartWhenPriced(t *testing.T) {
	t.Parallel()
	e := planEnv(t)
	store := subtitles.NewStore(e.db)
	ctx := context.Background()
	for i, tc := range []struct {
		limit float64
		want  string
	}{{0.000001, subtitles.PlanPriced}, {100, subtitles.PlanStarted}} {
		// Made by hand, so Start is recorded before the runner looks at it.
		id := fmt.Sprintf("hand-%d", i)
		if err := store.CreatePlan(ctx, subtitles.Plan{ID: id, Lang: "fr", Sig: id}, []subtitles.PlanItem{{RatingKey: "101", Label: "The Matrix"}}); err != nil {
			t.Fatal(err)
		}
		if err := store.SetPlanStart(ctx, id, &subtitles.PlanStart{ReadPGS: true, Limit: tc.limit}); err != nil {
			t.Fatal(err)
		}
		e.do(http.MethodPost, "/api/subtitles/translate/plans", fmt.Sprintf(`{"items":[{"rating_key":"1%d","lang":"fr"}]}`, i)) // wakes the runner
		v := e.waitPlan(id, tc.want)
		if tc.want == subtitles.PlanPriced && (v.Start == nil || v.Start.Over <= tc.limit) {
			t.Errorf("over its limit: start = %+v", v.Start)
		}
	}
}

func TestExpirePlans(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	store := subtitles.NewStore(e.db)
	ctx := context.Background()
	if err := store.CreatePlan(ctx, subtitles.Plan{ID: "old", Lang: "fr", Sig: "a"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE translate_plans SET created_at = ?`, time.Now().Add(-8*24*time.Hour).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := store.CreatePlan(ctx, subtitles.Plan{ID: "fresh", Lang: "fr", Sig: "b"}, nil); err != nil {
		t.Fatal(err)
	}
	if n, err := store.ExpirePlans(ctx); err != nil || n != 1 {
		t.Fatalf("expired = %d, %v", n, err)
	}
	if _, err := store.Plan(ctx, "old"); err == nil {
		t.Error("the 8 day old plan was kept")
	}
	if _, err := store.Plan(ctx, "fresh"); err != nil {
		t.Errorf("the fresh plan: %v", err)
	}
}

// The limit covers all the known estimated work: priced items and, when the
// Start reads them, the picture subtitles (a $2.80 total must not start under a
// $2.50 limit because $0.40 of it was reading cost).
func TestPlanKnownCost(t *testing.T) {
	t.Parallel()
	v := planViewOut{Total: 2.40, PGSCost: 0.40}
	for _, tc := range []struct {
		readPGS bool
		want    float64
	}{{false, 2.40}, {true, 2.80}} {
		if got := planKnownCost(v, tc.readPGS); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("readPGS=%v: known cost = %v, want %v", tc.readPGS, got, tc.want)
		}
		if got := pgsExtra(v, tc.readPGS); math.Abs(planKnownCost(v, tc.readPGS)-v.Total-got) > 1e-9 {
			t.Errorf("readPGS=%v: pgsExtra = %v", tc.readPGS, got)
		}
	}
}

// FinishPricing commits the state and the Start (with its Over) together.
func TestFinishPricingAtomic(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	store := subtitles.NewStore(e.db)
	ctx := context.Background()
	if err := store.CreatePlan(ctx, subtitles.Plan{ID: "p", Lang: "fr", Sig: "p"}, nil); err != nil {
		t.Fatal(err)
	}
	ok, err := store.FinishPricing(ctx, "p", subtitles.PlanPriced, &subtitles.PlanStart{Limit: 2.5, Over: 2.8})
	if err != nil || !ok {
		t.Fatalf("finish = %v, %v", ok, err)
	}
	p, err := store.Plan(ctx, "p")
	if err != nil || p.State != subtitles.PlanPriced || p.Start == nil || p.Start.Over != 2.8 || p.PricedAt == "" {
		t.Fatalf("plan = %+v, %v", p, err)
	}
	if ok, _ := store.FinishPricing(ctx, "p", subtitles.PlanStarting, nil); ok {
		t.Error("a plan no longer pricing was moved again")
	}
}

// Discarding a plan that is still pricing deletes it (#243), and the same items
// then get a new plan: "Price again" discards, then creates.
func TestTranslatePlanDiscardWhilePricingThenCreateAgain(t *testing.T) {
	t.Parallel()
	e := planEnv(t)
	body := `{"items":[{"rating_key":"101","lang":"fr"},{"rating_key":"102","lang":"fr"}]}`
	var first planViewOut
	e.do(http.MethodPost, "/api/subtitles/translate/plans", body).decode(t, &first)
	if r := e.do(http.MethodDelete, "/api/subtitles/translate/plans/"+first.ID, ""); r.Code != http.StatusNoContent {
		t.Fatalf("discard = %d", r.Code)
	}
	if r := e.do(http.MethodGet, "/api/subtitles/translate/plans/"+first.ID, ""); r.Code != http.StatusNotFound {
		t.Errorf("discarded plan = %d", r.Code)
	}
	var second planViewOut
	if r := e.do(http.MethodPost, "/api/subtitles/translate/plans", body); r.Code != http.StatusAccepted {
		t.Fatalf("create again = %d", r.Code)
	} else {
		r.decode(t, &second)
	}
	if second.ID == first.ID {
		t.Errorf("same plan came back: %s", second.ID)
	}
	e.waitPlan(second.ID, subtitles.PlanPriced)
}
