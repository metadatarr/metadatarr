package server

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/metadatarr/metadatarr/internal/scanner"
	"github.com/metadatarr/metadatarr/internal/webhook"
)

// Webhook rate limits: requests with the right secret, and with a wrong one.
func defaultWebhookLimits() (ok, bad *webhook.Limiter) {
	return webhook.NewLimiter(10, 100), webhook.NewLimiter(1, 10)
}

const webhookPathPrefix = "/api/webhooks/plex/"

// handlePlexWebhook receives a Plex webhook (public: authenticated by the
// secret in its URL) and queues an incremental rescan of the item it names.
func (s *Server) handlePlexWebhook(w http.ResponseWriter, r *http.Request) {
	valid, err := s.webhooks.Valid(r.Context(), r.PathValue("secret"))
	if err != nil {
		slog.Error("webhook secret", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the webhook configuration")
		return
	}
	if !valid {
		if !s.badHookLimit.Allow() {
			writeError(w, http.StatusTooManyRequests, "too many requests")
			return
		}
		writeError(w, http.StatusUnauthorized, "unknown webhook")
		return
	}
	if !s.hookLimit.Allow() {
		writeError(w, http.StatusTooManyRequests, "too many requests")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, webhook.MaxBody)
	ev, err := webhook.Parse(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.webhooks.Record(r.Context(), ev.Event); err != nil {
		slog.Warn("record webhook event", "err", err)
	}
	ignore := func(why string) {
		slog.Debug("webhook ignored", "event", ev.Event, "why", why)
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": why})
	}
	cfg, err := s.auth.Config(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the server configuration")
		return
	}
	if !cfg.Configured() {
		ignore("no Plex server selected")
		return
	}
	if ev.Server.UUID != "" && ev.Server.UUID != cfg.ServerID {
		ignore("event from another Plex server")
		return
	}
	lib, key, ok := ev.Target()
	if !ok {
		ignore("event does not change audited metadata")
		return
	}
	added, err := s.scanner.Enqueue(lib, key)
	if errors.Is(err, scanner.ErrQueueFull) {
		slog.Warn("webhook dropped", "item", key, "err", err)
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	status := "queued"
	if !added {
		status = "merged" // the item was already waiting: debounced
	}
	slog.Info("webhook", "event", ev.Event, "library", lib, "item", key, "status", status)
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

// handleWebhookInfo returns the webhook path to paste into Plex (with its
// secret: the signed-in admin needs it) and the last event received.
func (s *Server) handleWebhookInfo(w http.ResponseWriter, r *http.Request) {
	sec, err := s.webhooks.Secret(r.Context())
	if err != nil {
		slog.Error("webhook secret", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the webhook configuration")
		return
	}
	s.writeWebhookInfo(w, r, sec.Reveal())
}

// handleRotateWebhook replaces the secret: the old URL stops working.
func (s *Server) handleRotateWebhook(w http.ResponseWriter, r *http.Request) {
	sec, err := s.webhooks.Rotate(r.Context())
	if err != nil {
		slog.Error("rotate webhook secret", "err", err)
		writeError(w, http.StatusInternalServerError, "could not rotate the webhook secret")
		return
	}
	s.writeWebhookInfo(w, r, sec.Reveal())
}

func (s *Server) writeWebhookInfo(w http.ResponseWriter, r *http.Request, sec string) {
	st, err := s.webhooks.Status(r.Context())
	if err != nil {
		slog.Error("webhook status", "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":          webhookPathPrefix + sec,
		"last_event":    st.LastEvent,
		"last_event_at": st.LastEventAt,
		"queued":        s.scanner.Queued(),
	})
}
