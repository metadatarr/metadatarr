package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/bulk"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// historyEvent is one line of an item's History tab (#267).
type historyEvent struct {
	At   string  `json:"at"` // RFC 3339
	Kind string  `json:"kind"`
	Text string  `json:"text"`
	Cost float64 `json:"cost,omitempty"` // USD
	Href string  `json:"href,omitempty"`
	Lang string  `json:"lang,omitempty"` // the language of a subtitle or a text
}

// handleItemHistory tells what Metadatarr did for an item, newest first, from
// what it already keeps: subtitle drafts and jobs, AI texts and logos, and
// the last batch. Nothing is recorded for it, so a deleted draft leaves it.
func (s *Server) handleItemHistory(w http.ResponseWriter, r *http.Request) {
	events, err := s.itemHistory(r.Context(), r.PathValue("key"))
	if err != nil {
		slog.Error("item history", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the history")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) itemHistory(ctx context.Context, key string) ([]historyEvent, error) {
	out := []historyEvent{}
	add := func(e historyEvent) {
		if e.At != "" {
			out = append(out, e)
		}
	}
	drafts, err := s.subtitles.List(ctx, key, "")
	if err != nil {
		return nil, err
	}
	for _, d := range drafts {
		add(historyEvent{At: d.CreatedAt, Kind: "draft", Lang: d.Lang, Text: "Subtitle prepared: " + d.Source})
		saved := "Subtitle written to Plex by you"
		if d.WrittenBy == subtitles.WrittenByAIChecks {
			saved = fmt.Sprintf("Subtitle written to Plex, AI checks score %d", d.AIScore)
		}
		add(historyEvent{At: d.SavedAt, Kind: "saved", Lang: d.Lang, Text: saved})
		add(historyEvent{At: d.CheckedAt, Kind: "checked", Lang: d.Lang, Text: "Subtitle checked by you"})
	}
	checks, err := s.subtitles.AIChecks(ctx)
	if err != nil {
		return nil, err
	}
	for k, c := range checks { // by "item/language"
		if lang, ok := strings.CutPrefix(k, key+"/"); ok {
			add(historyEvent{At: c.CheckedAt, Kind: "ai_check", Lang: lang, Cost: c.Cost, Text: fmt.Sprintf("Subtitle scored %d by the AI check", c.Score)})
		}
	}
	if s.ai != nil {
		if out, err = s.aiHistory(ctx, key, out); err != nil {
			return nil, err
		}
	}
	s.bulk.mu.Lock()
	if j := s.bulk.job; j != nil {
		for _, it := range j.Items {
			if it.Key == key && it.Status == bulkApplied {
				add(historyEvent{At: j.UpdatedAt, Kind: "bulk", Href: "/review/batch", Text: bulkEvent(j, it)})
			}
		}
	}
	s.bulk.mu.Unlock()
	slices.SortStableFunc(out, func(a, b historyEvent) int { return strings.Compare(b.At, a.At) })
	return out, nil
}

func (s *Server) aiHistory(ctx context.Context, key string, out []historyEvent) ([]historyEvent, error) {
	jobs, err := s.ai.JobsOfItem(ctx, key)
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		what := map[string]string{ai.JobRunning: "started", ai.JobReady: "finished", ai.JobFailed: "failed", ai.JobCancelled: "cancelled"}[j.State]
		out = append(out, historyEvent{At: j.UpdatedAt, Kind: "job", Lang: j.Lang, Cost: j.Cost, Href: fmt.Sprintf("/jobs/%d", j.ID),
			Text: "AI subtitle job " + what})
	}
	texts, err := s.ai.DraftsOfItem(ctx, key)
	if err != nil {
		return nil, err
	}
	for _, d := range texts {
		if !d.NotFound {
			out = append(out, historyEvent{At: d.CreatedAt, Kind: "text", Lang: d.Lang, Cost: d.Cost, Text: "AI proposed a " + d.Field})
		}
	}
	logos, err := s.ai.Logos(ctx, key)
	if err != nil {
		return nil, err
	}
	for _, l := range logos {
		out = append(out, historyEvent{At: l.CreatedAt, Kind: "logo", Cost: l.Cost, Text: "AI made a logo"})
	}
	return out, nil
}

func bulkEvent(j *bulk.Job, it bulk.Item) string {
	if j.Action == bulkMatch {
		return "Matched to TMDB in a batch"
	}
	what := map[string]string{bulkLogo: "Logo", bulkPoster: "Poster", bulkBackground: "Background", bulkAIText: "Text"}[j.Action]
	if j.Action == bulkAIText && it.Before != "" {
		return "Text written to Plex in a batch. Before: " + it.Before
	}
	return what + " written to Plex in a batch"
}

// handleItemFile says which files Plex plays for a movie or an episode and
// how long it lasts, read from Plex now: the library scan does not keep it.
func (s *Server) handleItemFile(w http.ResponseWriter, r *http.Request) {
	pms, err := s.auth.ServerClient(r.Context())
	if err != nil {
		writeError(w, http.StatusConflict, "no Plex server is selected")
		return
	}
	it, err := pms.Item(r.Context(), r.PathValue("key"))
	if err != nil {
		slog.Warn("item file", "err", err)
		writeError(w, http.StatusBadGateway, "could not read the item from Plex")
		return
	}
	files, duration := []string{}, 0
	for _, m := range it.Media {
		duration = max(duration, m.Duration)
		for _, p := range m.Part {
			if p.File != "" {
				files = append(files, path.Base(strings.ReplaceAll(p.File, `\`, "/")))
			}
		}
	}
	out := map[string]any{"files": files, "duration_ms": duration}
	// With the media folders in the container, each file's hard links (#287).
	if active, err := s.hardlinks.Active(r.Context()); err == nil && active {
		links, err := s.itemLinks(r.Context(), r.PathValue("key"))
		if err != nil {
			slog.Warn("item hard links", "err", err)
		} else if len(links) > 0 {
			out["links"] = links
		}
	}
	writeJSON(w, http.StatusOK, out)
}
