package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// The AI translation plan kept on the server (#222, storyboard page 18). The
// plan is the first step of the translation job: opening it creates it here, the
// server prices its items in the background (2 at a time, the reference reads
// kept in SQLite), the page only shows the progress, and Start is one request
// that makes the jobs. Pricing makes no AI request and writes nothing to Plex.

const (
	planWorkers   = 2
	planReadTries = 3
	planLimitPad  = 1.25 // "Start when priced" limit: the projected total + 25 %
	maxPlanItems  = 5000
	planIdleCheck = time.Minute
)

// planRunner prices and starts the plans one at a time.
type planRunner struct {
	wake chan struct{}
	once sync.Once
}

func (s *Server) startPlanRunner(ctx context.Context) {
	s.plans.once.Do(func() {
		s.plans.wake = make(chan struct{}, 1)
		s.bg.Go(func() { s.planLoop(ctx) })
	})
}

func (s *Server) wakePlans() {
	select {
	case s.plans.wake <- struct{}{}:
	default:
	}
}

func (s *Server) planLoop(ctx context.Context) {
	for {
		s.runPlans(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.plans.wake:
		case <-time.After(planIdleCheck):
		}
	}
}

// runPlans does the work waiting: expiry, then the plans starting, then the
// pricing plans (oldest first, so a restart resumes where it was).
func (s *Server) runPlans(ctx context.Context) {
	if n, err := s.subtitles.ExpirePlans(ctx); err != nil {
		slog.Warn("expire translation plans", "err", err)
	} else if n > 0 {
		slog.Info("translation plans expired", "plans", n)
	}
	if err := s.subtitles.PruneRefReads(ctx); err != nil {
		slog.Warn("prune reference reads", "err", err)
	}
	for ctx.Err() == nil {
		starting, err := s.subtitles.Plans(ctx, subtitles.PlanStarting)
		if err != nil {
			slog.Error("list translation plans", "err", err)
			return
		}
		if len(starting) > 0 {
			s.startPlan(ctx, starting[0])
			continue
		}
		pricing, err := s.subtitles.Plans(ctx, subtitles.PlanPricing)
		if err != nil {
			slog.Error("list translation plans", "err", err)
			return
		}
		if len(pricing) == 0 {
			return
		}
		s.pricePlan(ctx, pricing[0])
	}
}

// planPreset is the preset an item was priced with.
type planPreset struct {
	ID     int64                    `json:"id"`
	Name   string                   `json:"name"`
	Own    bool                     `json:"own"`
	Chosen bool                     `json:"chosen"`
	Steps  map[string]ai.StepConfig `json:"steps"`
	Owner  map[string]string        `json:"owner"`
}

// planPrice is what pricing wrote down for a priced item.
type planPrice struct {
	Cost   float64    `json:"cost"`
	Batch  bool       `json:"batch"`
	Preset planPreset `json:"preset"`
}

// planNote is what it wrote for an item left out (reason) or one with only
// picture subtitles (cost of reading them).
type planNote struct {
	Reason string  `json:"reason,omitempty"`
	Cost   float64 `json:"cost,omitempty"`
}

// priceItem prices one item as GET …/subtitles/translate does, with the kept
// reference read. It answers the status and what to keep.
func (s *Server) priceItem(ctx context.Context, key, lang string, overrides map[string]int64) (string, any) {
	d, err := s.checks.Detail(ctx, key)
	if err != nil {
		return subtitles.ItemSkipped, planNote{Reason: "item not found"}
	}
	st, err := s.newStudio(ctx, d)
	if err != nil {
		return subtitles.ItemSkipped, planNote{Reason: "could not read the server configuration"}
	}
	st.memo = true
	src, apiErr := st.translationSource(ctx, 0, lang)
	// A 502 is Plex failing to answer, not the item lacking a reference: try
	// again before leaving the item out (nothing failed is kept).
	for attempt := 1; attempt < planReadTries && apiErr != nil && apiErr.status == http.StatusBadGateway; attempt++ {
		select {
		case <-ctx.Done():
			return subtitles.ItemSkipped, planNote{Reason: apiErr.msg}
		case <-time.After(time.Duration(attempt) * planReadWait):
		}
		src, apiErr = st.translationSource(ctx, 0, lang)
	}
	if apiErr == errTimingOnly { // what reading its text would cost (#104): the plan offers it
		if x, xErr := st.pgsStream(ctx, strconv.Itoa(src.refID)); xErr == nil {
			if timing, ok, _ := s.subtitles.Embedded(ctx, x.partKey, x.index); ok {
				if e, err := s.estimateImageText(ctx, len(timing)); err == nil {
					return subtitles.ItemPGS, planNote{Cost: math.Max(0, e.Cost)}
				}
			}
		}
		return subtitles.ItemSkipped, planNote{Reason: apiErr.msg}
	}
	if apiErr != nil {
		return subtitles.ItemSkipped, planNote{Reason: apiErr.msg}
	}
	ownerKey, _, _ := presetOwner(d)
	ps, err := s.itemPreset(ctx, st, overrides[ownerKey])
	if err != nil {
		return subtitles.ItemSkipped, planNote{Reason: "its preset could not be read"}
	}
	e, err := s.ai.EstimateSteps(ctx, s.jobInput(ctx, st, src, lang), ps.steps, false)
	if err != nil {
		_, msg := aiErrorMessage(err)
		return subtitles.ItemSkipped, planNote{Reason: msg}
	}
	batch := ps.preset.Mode() != ai.ModeNow
	cost := e.Cost
	if batch {
		cost = e.BatchCost
	}
	steps := map[string]ai.StepConfig{}
	for k, v := range ps.steps {
		steps[string(k)] = v
	}
	return subtitles.ItemPriced, planPrice{Cost: cost, Batch: batch, Preset: planPreset{ID: ps.preset.ID, Name: ps.preset.Name, Own: ps.own,
		Chosen: ps.chosen, Steps: steps, Owner: ps.owner}}
}

// pricePlan prices the pending items of a plan, 2 at a time, then moves the
// plan to priced, and on to starting when a Start was waiting for it.
func (s *Server) pricePlan(ctx context.Context, p subtitles.Plan) {
	items, err := s.subtitles.PlanItems(ctx, p.ID)
	if err != nil {
		slog.Error("read translation plan", "plan", p.ID, "err", err)
		return
	}
	var todo []subtitles.PlanItem
	for _, it := range items {
		if it.Status == subtitles.ItemPending {
			todo = append(todo, it)
		}
	}
	next := 0
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range min(planWorkers, len(todo)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				mu.Lock()
				if next >= len(todo) {
					mu.Unlock()
					return
				}
				it := todo[next]
				next++
				mu.Unlock()
				cur, err := s.subtitles.Plan(ctx, p.ID) // a discarded plan stops; presets picked meanwhile count
				if err != nil || cur.State != subtitles.PlanPricing {
					mu.Lock()
					next = len(todo)
					mu.Unlock()
					return
				}
				status, res := s.priceItem(ctx, it.RatingKey, p.Lang, cur.Overrides)
				if err := s.subtitles.SetPlanItem(ctx, p.ID, it.RatingKey, status, res); err != nil {
					slog.Error("store translation plan item", "plan", p.ID, "item", it.RatingKey, "err", err)
				}
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	cur, err := s.subtitles.Plan(ctx, p.ID)
	if err != nil || cur.State != subtitles.PlanPricing {
		return
	}
	v, err := s.planView(ctx, cur)
	if err != nil {
		return
	}
	// One write decides: the state and the Start (with the total that went over)
	// are committed together, so the page never sees "priced" without its answer.
	to, start := string(subtitles.PlanPriced), cur.Start
	if cur.Start != nil {
		if known := planKnownCost(v, cur.Start.ReadPGS); cur.Start.Limit <= 0 || known <= cur.Start.Limit+1e-9 {
			to = string(subtitles.PlanStarting)
		} else {
			st := *cur.Start // over the limit: the plan waits for a new Start
			st.Over = known
			start = &st
		}
	}
	if _, err := s.subtitles.FinishPricing(ctx, p.ID, to, start); err != nil {
		slog.Error("finish pricing translation plan", "plan", p.ID, "err", err)
	}
}

// planKnownCost is all the estimated work known so far: the priced items, plus
// the reading of the picture subtitles when the Start asks for it.
func planKnownCost(v planViewOut, readPGS bool) float64 {
	if readPGS {
		return v.Total + v.PGSCost
	}
	return v.Total
}

func pgsExtra(v planViewOut, readPGS bool) float64 {
	if readPGS {
		return v.PGSCost
	}
	return 0
}

// startPlan makes the jobs of a plan whose Start was given. An item already
// started (a restart part way) is skipped.
func (s *Server) startPlan(ctx context.Context, p subtitles.Plan) {
	items, err := s.subtitles.PlanItems(ctx, p.ID)
	if err != nil {
		slog.Error("read translation plan", "plan", p.ID, "err", err)
		return
	}
	opts := subtitles.PlanStart{ReadPGS: true}
	if p.Start != nil {
		opts = *p.Start
	}
	for _, it := range items {
		if ctx.Err() != nil {
			return
		}
		if it.Status != subtitles.ItemPriced && (it.Status != subtitles.ItemPGS || !opts.ReadPGS) {
			continue
		}
		if err := s.startPlanItem(ctx, p, it, opts); err != nil {
			slog.Warn("translation plan: item not started", "plan", p.ID, "item", it.RatingKey, "err", err)
			_ = s.subtitles.SetPlanItemStatus(ctx, p.ID, it.RatingKey, subtitles.ItemFailed, err.Error())
			continue
		}
		_ = s.subtitles.SetPlanItemStatus(ctx, p.ID, it.RatingKey, subtitles.ItemStarted, "")
	}
	if _, err := s.subtitles.SetPlanState(ctx, p.ID, subtitles.PlanStarting, subtitles.PlanStarted); err != nil {
		slog.Error("finish translation plan", "plan", p.ID, "err", err)
	}
}

// startPlanItem starts one item's translation as POST …/subtitles/translate does.
func (s *Server) startPlanItem(ctx context.Context, p subtitles.Plan, it subtitles.PlanItem, opts subtitles.PlanStart) error {
	d, err := s.checks.Detail(ctx, it.RatingKey)
	if err != nil {
		return errors.New("item not found")
	}
	st, err := s.newStudio(ctx, d)
	if err != nil {
		return errors.New("could not read the server configuration")
	}
	st.memo = true
	ownerKey, _, _ := presetOwner(d)
	ps, err := s.itemPreset(ctx, st, p.Overrides[ownerKey])
	if err != nil {
		return errors.New("its preset could not be read")
	}
	mode := ps.preset.Mode()
	src, apiErr := st.translationSource(ctx, 0, p.Lang)
	if apiErr == errTimingOnly && opts.ReadPGS {
		x, xErr := st.pgsStream(ctx, strconv.Itoa(src.refID))
		if xErr == nil {
			xErr = s.startPGSRead(st, x, false, func(ctx context.Context) {
				if _, err := s.translateJob(ctx, st, src.refID, p.Lang, mode, false, !opts.ReviewAll, p.ID, ps); err != nil {
					slog.Warn("translate after reading PGS text", "item", st.item.RatingKey, "err", err)
				}
			})
		}
		if xErr != nil {
			return errors.New(xErr.msg)
		}
		return nil
	}
	if apiErr != nil {
		return errors.New(apiErr.msg)
	}
	if _, err := s.createTranslateJob(ctx, st, src, p.Lang, mode, false, !opts.ReviewAll, p.ID, ps); err != nil {
		_, msg := aiErrorMessage(err)
		return errors.New(msg)
	}
	return nil
}

// planGroup is the plan's items of one show or film.
type planGroup struct {
	Key      string                   `json:"key"`
	Title    string                   `json:"title"`
	Type     string                   `json:"type"`
	PresetID int64                    `json:"preset_id"`
	Name     string                   `json:"name"`
	Steps    map[string]ai.StepConfig `json:"steps"`
	N        int                      `json:"n"`
	Cost     float64                  `json:"cost"`
	Chosen   bool                     `json:"chosen"`
	Batch    bool                     `json:"batch"`
}

// planViewOut is a plan as the API shows it.
type planViewOut struct {
	ID        string               `json:"id"`
	State     string               `json:"state"`
	Lang      string               `json:"lang"`
	Items     int                  `json:"items"`  // in the plan
	Priced    int                  `json:"priced"` // looked at so far (priced, picture-only or left out)
	Groups    []planGroup          `json:"groups"`
	Skipped   []string             `json:"skipped"`
	PGS       int                  `json:"pgs"`
	PGSCost   float64              `json:"pgs_cost"`
	Total     float64              `json:"total"`     // the priced items' cost
	Projected float64              `json:"projected"` // the average so far × the items still to price
	AllBatch  bool                 `json:"all_batch"`
	NoneBatch bool                 `json:"none_batch"`
	Failed    []string             `json:"failed"` // items that did not start
	Started   int                  `json:"started"`
	CreatedAt string               `json:"created_at"`
	PricedAt  string               `json:"priced_at,omitempty"`
	Start     *subtitles.PlanStart `json:"start,omitempty"`
	Labels    []string             `json:"-"`
}

func (s *Server) planView(ctx context.Context, p subtitles.Plan) (planViewOut, error) {
	items, err := s.subtitles.PlanItems(ctx, p.ID)
	if err != nil {
		return planViewOut{}, err
	}
	v := planViewOut{ID: p.ID, State: p.State, Lang: p.Lang, Items: len(items), Groups: []planGroup{}, Skipped: []string{}, Failed: []string{},
		CreatedAt: p.CreatedAt, PricedAt: p.PricedAt, Start: p.Start, AllBatch: true, NoneBatch: true}
	groups := map[string]*planGroup{}
	var order []string
	pending, pricedN := 0, 0
	for _, it := range items {
		switch it.Status {
		case subtitles.ItemPending:
			pending++
			continue
		case subtitles.ItemFailed:
			v.Failed = append(v.Failed, it.Label+": "+it.Error)
		case subtitles.ItemStarted:
			v.Started++
		}
		v.Priced++
		switch it.Status {
		case subtitles.ItemSkipped:
			var n planNote
			_ = json.Unmarshal(it.Result, &n)
			v.Skipped = append(v.Skipped, it.Label+": "+n.Reason)
		case subtitles.ItemPGS:
			var n planNote
			_ = json.Unmarshal(it.Result, &n)
			v.PGS++
			v.PGSCost += n.Cost
		default:
			var pr planPrice
			if json.Unmarshal(it.Result, &pr) != nil || pr.Preset.Owner == nil {
				continue
			}
			pricedN++
			cost := math.Max(0, pr.Cost)
			v.Total += cost
			v.AllBatch = v.AllBatch && pr.Batch
			v.NoneBatch = v.NoneBatch && !pr.Batch
			k := cmp.Or(pr.Preset.Owner["rating_key"], it.RatingKey)
			g := groups[k]
			if g == nil {
				g = &planGroup{Key: k, Title: cmp.Or(pr.Preset.Owner["title"], it.Label), Type: pr.Preset.Owner["type"], PresetID: pr.Preset.ID,
					Name: pr.Preset.Name, Steps: pr.Preset.Steps, Chosen: pr.Preset.Chosen, Batch: pr.Batch}
				groups[k] = g
				order = append(order, k)
			}
			g.N++
			g.Cost += cost
		}
	}
	for _, k := range order {
		v.Groups = append(v.Groups, *groups[k])
	}
	if pricedN > 0 {
		v.Projected = v.Total / float64(pricedN) * float64(pricedN+pending)
	} else {
		v.Projected = v.Total
	}
	return v, nil
}

// planParam is a plan's id: 32 hex digits.
func planID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) plansReady(w http.ResponseWriter, r *http.Request) bool {
	if s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return false
	}
	return true
}

func (s *Server) openPlan(w http.ResponseWriter, r *http.Request) (subtitles.Plan, bool) {
	if !s.plansReady(w, r) {
		return subtitles.Plan{}, false
	}
	p, err := s.subtitles.Plan(r.Context(), r.PathValue("id"))
	if errors.Is(err, subtitles.ErrPlanNotFound) {
		writeError(w, http.StatusNotFound, "plan not found")
		return p, false
	} else if err != nil {
		slog.Error("read translation plan", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the plan")
		return p, false
	}
	return p, true
}

func (s *Server) writePlan(w http.ResponseWriter, status int, p subtitles.Plan) {
	v, err := s.planView(context.Background(), p)
	if err != nil {
		slog.Error("read translation plan", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the plan")
		return
	}
	writeJSON(w, status, v)
}

// handleCreatePlan creates the plan of a selection, or answers the open one of
// the same items (FR-001). Body: {"items": [{"rating_key": "1", "lang": "fr"}]}.
func (s *Server) handleCreatePlan(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var body struct {
		Items []struct {
			RatingKey string `json:"rating_key"`
			Lang      string `json:"lang"`
		} `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Items) == 0 || len(body.Items) > maxPlanItems {
		writeError(w, http.StatusBadRequest, fmt.Sprintf(`body must be {"items": [{"rating_key": "1", "lang": "fr"}]} (1 to %d items)`, maxPlanItems))
		return
	}
	if !s.plansReady(w, r) {
		return
	}
	ctx := r.Context()
	lang := body.Items[0].Lang
	var keys []string
	seen := map[string]bool{}
	for _, it := range body.Items {
		if it.Lang != lang || !langParam.MatchString(lang) || it.RatingKey == "" {
			writeError(w, http.StatusBadRequest, "every item needs a rating_key, and one language (two letters) for the whole plan")
			return
		}
		if !seen[it.RatingKey] {
			seen[it.RatingKey] = true
			keys = append(keys, it.RatingKey)
		}
	}
	slices.Sort(keys)
	sum := sha256.Sum256([]byte(lang + "\n" + strings.Join(keys, ",")))
	sig := hex.EncodeToString(sum[:])
	if p, ok, err := s.subtitles.FindPlan(ctx, sig); err != nil {
		slog.Error("find translation plan", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the plan")
		return
	} else if ok {
		s.writePlan(w, http.StatusOK, p)
		return
	}
	items := make([]subtitles.PlanItem, 0, len(keys))
	for _, k := range keys {
		label := k
		if d, err := s.checks.Detail(ctx, k); err == nil {
			label = jobTitle(d)
		}
		items = append(items, subtitles.PlanItem{RatingKey: k, Label: label})
	}
	p := subtitles.Plan{ID: planID(), Lang: lang, Sig: sig}
	if err := s.subtitles.CreatePlan(ctx, p, items); err != nil {
		slog.Error("create translation plan", "err", err)
		writeError(w, http.StatusInternalServerError, "could not store the plan")
		return
	}
	s.wakePlans()
	got, err := s.subtitles.Plan(ctx, p.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the plan")
		return
	}
	s.writePlan(w, http.StatusAccepted, got)
}

func (s *Server) handleGetPlan(w http.ResponseWriter, r *http.Request) {
	if p, ok := s.openPlan(w, r); ok {
		s.writePlan(w, http.StatusOK, p)
	}
}

// handlePatchPlan changes a group's preset for this job and prices that group
// again at once (FR-005): {"preset": {"<show or film key>": id}} (id 0: back
// to the show's own), or {"cancel_start": true}.
func (s *Server) handlePatchPlan(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Preset      map[string]int64 `json:"preset"`
		CancelStart bool             `json:"cancel_start"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || (len(body.Preset) == 0 && !body.CancelStart) {
		writeError(w, http.StatusBadRequest, `body must be {"preset": {"<show or film key>": 3}} or {"cancel_start": true}`)
		return
	}
	p, ok := s.openPlan(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if p.State != subtitles.PlanPricing && p.State != subtitles.PlanPriced {
		writeError(w, http.StatusConflict, "this plan was started")
		return
	}
	if body.CancelStart {
		if err := s.subtitles.SetPlanStart(ctx, p.ID, nil); err != nil {
			writeError(w, http.StatusInternalServerError, "could not store the plan")
			return
		}
	}
	changed := map[string]bool{}
	for key, id := range body.Preset {
		if id > 0 {
			if _, err := s.ai.Preset(ctx, id); err != nil {
				jobPresetError(w, err)
				return
			}
			p.Overrides[key] = id
		} else {
			delete(p.Overrides, key)
		}
		changed[key] = true
	}
	if len(changed) > 0 {
		if err := s.subtitles.SetPlanOverrides(ctx, p.ID, p.Overrides); err != nil {
			writeError(w, http.StatusInternalServerError, "could not store the plan")
			return
		}
		s.repriceGroups(ctx, p, changed)
	}
	got, err := s.subtitles.Plan(ctx, p.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the plan")
		return
	}
	s.writePlan(w, http.StatusOK, got)
}

// repriceGroups prices again the priced items of the groups (from the kept
// reference reads, so it takes a moment).
func (s *Server) repriceGroups(ctx context.Context, p subtitles.Plan, groups map[string]bool) {
	items, err := s.subtitles.PlanItems(ctx, p.ID)
	if err != nil {
		return
	}
	var todo []subtitles.PlanItem
	for _, it := range items {
		var pr planPrice
		if it.Status == subtitles.ItemPriced && json.Unmarshal(it.Result, &pr) == nil && groups[pr.Preset.Owner["rating_key"]] {
			todo = append(todo, it)
		}
	}
	var wg sync.WaitGroup
	ch := make(chan subtitles.PlanItem)
	for range min(planWorkers, len(todo)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range ch {
				status, res := s.priceItem(ctx, it.RatingKey, p.Lang, p.Overrides)
				if err := s.subtitles.SetPlanItem(ctx, p.ID, it.RatingKey, status, res); err != nil {
					slog.Error("store translation plan item", "plan", p.ID, "item", it.RatingKey, "err", err)
				}
			}
		}()
	}
	for _, it := range todo {
		ch <- it
	}
	close(ch)
	wg.Wait()
}

// handleStartPlan starts a plan (FR-006). Body: {"review_all": false,
// "read_pgs": true, "limit": 3.83}. A priced plan starts at once (the server
// makes the jobs); while it is priced, Start waits for it and starts if the
// total stays at or under the limit (default: the projected total + 25 %).
func (s *Server) handleStartPlan(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		ReviewAll bool    `json:"review_all"`
		ReadPGS   bool    `json:"read_pgs"`
		Limit     float64 `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Limit < 0 || math.IsNaN(body.Limit) || math.IsInf(body.Limit, 0) {
		writeError(w, http.StatusBadRequest, `body must be {"review_all": false, "read_pgs": true, "limit": 3.83}`)
		return
	}
	p, ok := s.openPlan(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	opts := &subtitles.PlanStart{ReviewAll: body.ReviewAll, ReadPGS: body.ReadPGS}
	switch p.State {
	case subtitles.PlanPriced:
		if err := s.subtitles.SetPlanStart(ctx, p.ID, opts); err != nil {
			writeError(w, http.StatusInternalServerError, "could not store the plan")
			return
		}
		if _, err := s.subtitles.SetPlanState(ctx, p.ID, subtitles.PlanPriced, subtitles.PlanStarting); err != nil {
			writeError(w, http.StatusInternalServerError, "could not start the plan")
			return
		}
		s.wakePlans()
	case subtitles.PlanPricing:
		limit := body.Limit
		if limit == 0 {
			v, err := s.planView(ctx, p)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "could not read the plan")
				return
			}
			limit = math.Ceil((v.Projected+pgsExtra(v, body.ReadPGS))*planLimitPad*100) / 100
			limit = max(limit, 0.01)
		}
		opts.Limit = limit
		if err := s.subtitles.SetPlanStart(ctx, p.ID, opts); err != nil {
			writeError(w, http.StatusInternalServerError, "could not store the plan")
			return
		}
	default:
		writeError(w, http.StatusConflict, "this plan was already started")
		return
	}
	got, err := s.subtitles.Plan(ctx, p.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the plan")
		return
	}
	s.writePlan(w, http.StatusAccepted, got)
}

// handleDiscardPlan discards a plan that was not started (FR-007).
func (s *Server) handleDiscardPlan(w http.ResponseWriter, r *http.Request) {
	p, ok := s.openPlan(w, r)
	if !ok {
		return
	}
	if p.State == subtitles.PlanStarting || p.State == subtitles.PlanStarted {
		writeError(w, http.StatusConflict, "this plan was started")
		return
	}
	if err := s.subtitles.DeletePlan(r.Context(), p.ID); err != nil {
		slog.Error("discard translation plan", "err", err)
		writeError(w, http.StatusInternalServerError, "could not discard the plan")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// planRows lists the plans not started, for the Jobs page (FR-008).
func (s *Server) planRows(ctx context.Context) []planViewOut {
	out := []planViewOut{}
	if s.ai == nil {
		return out
	}
	ps, err := s.subtitles.Plans(ctx, subtitles.PlanPricing, subtitles.PlanPriced, subtitles.PlanStarting)
	if err != nil {
		slog.Error("list translation plans", "err", err)
		return out
	}
	for _, p := range ps {
		if v, err := s.planView(ctx, p); err == nil {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b planViewOut) int { return strings.Compare(b.CreatedAt, a.CreatedAt) })
	return out
}

// planReadWait is the pause (times the attempt) before a failed reference read
// is tried again.
var planReadWait = 5 * time.Second
