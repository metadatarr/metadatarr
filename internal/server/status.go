package server

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/scanner"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

const (
	balanceTTL = 5 * time.Minute // OpenRouter is asked for the balance at most this often
	reviewTTL  = time.Minute
)

// statusCache keeps what is too slow to work out on every status poll (#260).
type statusCache struct {
	mu         sync.Mutex
	balance    *float64
	balanceAt  time.Time
	balanceKey string // the API key the balance is for
	review     int
	reviewAt   time.Time
	drafts     string // the waiting drafts review was counted from
}

type statusLibrary struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Type  string `json:"type"`
	Count int    `json:"count"` // movies or shows
}

type statusView struct {
	Running    int             `json:"running"`
	Review     int             `json:"review"`
	SpentMonth float64         `json:"spent_month"`
	Balance    *float64        `json:"balance"` // null: unknown, or no key
	Scan       *scanner.Scan   `json:"scan"`
	Libraries  []statusLibrary `json:"libraries"`
}

// handleStatus feeds the application frame: the side menu's counts and
// libraries, and the status bar. The UI polls it.
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, err := s.status(ctx)
	if err != nil {
		slog.Error("status", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the status")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) status(ctx context.Context) (statusView, error) {
	v := statusView{Running: runningOthers(s.otherJobs(ctx, "")), Libraries: []statusLibrary{}}
	libs, err := s.scanner.Libraries(ctx)
	if err != nil {
		return v, err
	}
	for _, l := range libs {
		v.Libraries = append(v.Libraries, statusLibrary{Key: l.Key, Title: l.Title, Type: l.Type, Count: l.Counts[l.Type]})
	}
	if scan, err := s.scanner.Latest(ctx); err == nil {
		v.Scan = &scan
	}
	if s.ai != nil {
		n, spent, err := s.ai.JobCounts(ctx, monthStart(time.Now()))
		if err != nil {
			return v, err
		}
		v.Running, v.SpentMonth = v.Running+n, spent
		for _, p := range s.planRows(ctx) {
			if p.State == subtitles.PlanPricing || p.State == subtitles.PlanStarting {
				v.Running++
			}
		}
		v.Balance = s.cachedBalance(ctx)
	}
	v.Review, err = s.reviewCount(ctx)
	return v, err
}

// cachedBalance is the OpenRouter balance, nil if unknown. A failed read is
// kept as long as a good one, so an outage doesn't slow every poll.
func (s *Server) cachedBalance(ctx context.Context) *float64 {
	c, cfg, err := s.ai.Client(ctx)
	if err != nil {
		return nil
	}
	key := cfg.APIKey.Reveal()
	s.frame.mu.Lock()
	defer s.frame.mu.Unlock()
	if s.frame.balanceKey == key && time.Since(s.frame.balanceAt) < balanceTTL {
		return s.frame.balance
	}
	s.frame.balance, s.frame.balanceAt, s.frame.balanceKey = nil, time.Now(), key
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if cr, err := c.Credits(ctx); err == nil {
		b := cr.Total - cr.Usage
		s.frame.balance = &b
	}
	return s.frame.balance
}

// reviewCount counts what waits for the user: the subtitle drafts of the
// Review queue, and the metadata batch when it is ready to be written.
func (s *Server) reviewCount(ctx context.Context) (int, error) {
	n := 0
	s.bulk.mu.Lock()
	if s.bulk.job != nil && s.bulk.job.State == bulkReady {
		n = 1
	}
	s.bulk.mu.Unlock()

	work, err := s.rowWork(ctx, false)
	if err != nil {
		return 0, err
	}
	var ids []string
	for _, w := range work {
		if w.State == subtitles.WorkReady {
			ids = append(ids, w.DraftID)
		}
	}
	if len(ids) == 0 {
		return n, nil
	}
	// The full list is only read when the waiting drafts changed.
	slices.Sort(ids)
	drafts := strings.Join(ids, ",")
	s.frame.mu.Lock()
	if s.frame.drafts == drafts && time.Since(s.frame.reviewAt) < reviewTTL {
		defer s.frame.mu.Unlock()
		return n + s.frame.review, nil
	}
	s.frame.mu.Unlock()
	rows, _, err := s.subtitleOverview(ctx)
	if err != nil {
		return 0, err
	}
	waiting := 0
	for _, r := range rows {
		if r.State == subtitles.StateReady && r.Work != nil && r.Work.DraftID != "" {
			waiting++
		}
	}
	s.frame.mu.Lock()
	s.frame.review, s.frame.reviewAt, s.frame.drafts = waiting, time.Now(), drafts
	s.frame.mu.Unlock()
	return n + waiting, nil
}
