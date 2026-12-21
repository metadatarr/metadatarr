package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/secret"
)

// handleAIStatus tells the UI whether AI drafts are available.
func (s *Server) handleAIStatus(w http.ResponseWriter, r *http.Request) {
	if s.ai == nil {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false, "web_search": false})
		return
	}
	cfg, err := s.ai.Config(r.Context())
	if err != nil {
		slog.Error("ai config", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read settings")
		return
	}
	models := map[string]string{}
	for _, c := range ai.Cases {
		models[c] = cfg.Model(c)
	}
	costs, err := s.ai.TypicalCosts(r.Context())
	if err != nil {
		slog.Error("ai costs", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the past costs")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": cfg.APIKey.IsSet(), "web_search": cfg.WebSearch, "models": models,
		"replaced": cfg.Replaced, "costs": costs})
}

// aiError answers an AI failure with a message the user can act on. Errors
// never contain the key: it only travels in a request header.
func aiError(w http.ResponseWriter, err error) {
	status, msg := aiErrorMessage(err)
	writeError(w, status, msg)
}

func aiErrorMessage(err error) (int, string) {
	var se *ai.SetupError
	var ae *ai.AnswerError
	switch {
	case errors.As(err, &se):
		return http.StatusConflict, se.Msg
	case errors.As(err, &ae):
		return http.StatusBadGateway, ae.Msg
	case errors.Is(err, ai.ErrNoKey):
		return http.StatusConflict, "no OpenRouter API key configured"
	case errors.Is(err, ai.ErrUnauthorized), errors.Is(err, ai.ErrNoCredits):
		return http.StatusBadGateway, err.Error()
	}
	slog.Warn("ai request", "err", err)
	msg := "could not reach the AI endpoint"
	if _, detail, ok := strings.Cut(err.Error(), ": HTTP "); ok {
		msg = "the AI endpoint refused the request (HTTP " + detail + ")"
	}
	return http.StatusBadGateway, msg
}

// handleAITest checks an OpenRouter key: the one in the body if given, else
// the configured one. It always answers 200 with {ok, error}.
func (s *Server) handleAITest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var body struct {
		APIKey string `json:"api_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, `body must be {"api_key": "..."} or empty`)
		return
	}
	if s.ai == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "AI assist is not available"})
		return
	}
	c, cfg, err := s.ai.Client(r.Context())
	if body.APIKey != "" {
		c, err = s.ai.NewClient(cfg.BaseURL, secret.String(body.APIKey)), nil
	}
	if err == nil {
		err = c.Validate(r.Context())
	}
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case errors.Is(err, ai.ErrNoKey):
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "no OpenRouter API key configured"})
	case errors.Is(err, ai.ErrUnauthorized):
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "OpenRouter rejected the API key"})
	default:
		slog.Warn("ai key test", "err", err)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "could not reach the AI endpoint"})
	}
}

// handleAIModels lists the models that fit a case (?case=translate|web|draft;
// all models without it). ?refresh=1 reloads the cached list. An endpoint
// without a model list answers {"models": null}: the UI falls back to text.
func (s *Server) handleAIModels(w http.ResponseWriter, r *http.Request) {
	cs := r.URL.Query().Get("case")
	if cs != "" && !slices.Contains(ai.Cases, cs) {
		writeError(w, http.StatusBadRequest, "case must be one of "+strings.Join(ai.Cases, ", "))
		return
	}
	if s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return
	}
	models, fetchedAt, err := s.ai.Models(r.Context(), r.URL.Query().Get("refresh") == "1")
	if errors.Is(err, ai.ErrNoModelList) {
		writeJSON(w, http.StatusOK, map[string]any{"models": nil, "fetched_at": ""})
		return
	}
	if err != nil {
		aiError(w, err)
		return
	}
	out := []ai.Model{}
	for _, m := range models {
		if cs == "" || m.Fits(cs) {
			out = append(out, m)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": out, "fetched_at": fetchedAt})
}

// handleAIText drafts one text field of an item in its target language.
// Body: {"field": "summary|tagline|title", "web": false, "regenerate": true}.
// Nothing is written to Plex: the UI puts the draft in the edit form.
func (s *Server) handleAIText(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Field      string `json:"field"`
		Web        *bool  `json:"web"`
		Regenerate bool   `json:"regenerate"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !ai.IsField(body.Field) {
		writeError(w, http.StatusBadRequest, `body must be {"field": "summary|tagline|title", "web": true, "regenerate": false}`)
		return
	}
	if s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return
	}
	d, ok := s.editableItem(w, r)
	if !ok {
		return
	}
	draft, err := s.ai.Draft(r.Context(), body.Field, draftItem(d, body.Field),
		ai.Options{Web: body.Web, Regenerate: body.Regenerate})
	if err != nil {
		aiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, draft)
}

// draftItem is what the model is told about an item: no token, no Plex URL.
func draftItem(d checks.ItemDetail, field string) ai.Item {
	it := ai.Item{RatingKey: d.RatingKey, Type: d.Type, Title: d.Title, OriginalTitle: d.OriginalTitle, Year: d.Year,
		SeasonIndex: d.SeasonIndex, Genres: d.Genres, TargetLanguage: d.TargetLanguage}
	for _, g := range d.GUIDs {
		if strings.HasPrefix(g, "imdb://") || strings.HasPrefix(g, "tmdb://") || strings.HasPrefix(g, "tvdb://") {
			it.GUIDs = append(it.GUIDs, g)
		}
	}
	if d.Parent != nil {
		it.ParentTitle = d.Parent.Title
	}
	if d.TMDB == nil {
		return it
	}
	it.OriginalLanguage = d.TMDB.OriginalLanguage
	if it.OriginalTitle == "" {
		it.OriginalTitle = d.TMDB.OriginalTitle
	}
	if it.Year == 0 {
		it.Year = d.TMDB.Year
	}
	for _, tr := range d.TMDB.Translations {
		text := map[string]string{ai.FieldSummary: tr.Overview, ai.FieldTagline: tr.Tagline, ai.FieldTitle: tr.Title}[field]
		if lang := checks.NormLang(tr.Language); lang != "" && lang != d.TargetLanguage && strings.TrimSpace(text) != "" {
			it.Sources = append(it.Sources, ai.Source{Lang: lang, Text: text})
		}
	}
	return it
}
