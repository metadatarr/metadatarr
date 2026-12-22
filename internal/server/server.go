// Package server wires the HTTP API and the embedded web UI.
package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/auth"
	"github.com/metadatarr/metadatarr/internal/bulk"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/hardlink"
	"github.com/metadatarr/metadatarr/internal/opensubtitles"
	"github.com/metadatarr/metadatarr/internal/releasenotes"
	"github.com/metadatarr/metadatarr/internal/scanner"
	"github.com/metadatarr/metadatarr/internal/secret"
	"github.com/metadatarr/metadatarr/internal/settings"
	"github.com/metadatarr/metadatarr/internal/subtitles"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/version"
	"github.com/metadatarr/metadatarr/internal/webhook"
)

// Deps are the services the HTTP handlers use.
type Deps struct {
	Settings *settings.Service
	Auth     *auth.Manager
	Scanner  *scanner.Manager
	TMDB     *tmdb.Linker
	Fanart   *fanart.Fetcher
	Checks   *checks.Engine
	// Hardlinks checks the media files' hard links (#287).
	Hardlinks *hardlink.Checker
	AI        *ai.Service // nil: AI assist unavailable
	Webhooks  *webhook.Store
	// Subtitles keeps the subtitle drafts.
	Subtitles *subtitles.Store
	// Bulk keeps the batch action from the lists (#233).
	Bulk *bulk.Store
	// OpenSubtitles is the optional OpenSubtitles.com source (nil: unavailable).
	OpenSubtitles *opensubtitles.Service
	// PlexDownloadWait bounds the wait for a subtitle Plex downloads (default 30 s).
	PlexDownloadWait time.Duration
	// PlexSearchTimeout bounds Plex's subtitle search and download request (default 20 s).
	PlexSearchTimeout time.Duration
	// WebhookLimit and BadWebhookLimit rate-limit the Plex webhook endpoint
	// (requests with the right and a wrong secret; default: 10/s and 1/s).
	WebhookLimit, BadWebhookLimit *webhook.Limiter
	// FetchImage downloads a TMDB or fanart.tv image (default: over HTTPS).
	FetchImage FetchImageFunc
	// APIToken (METADATARR_API_TOKEN, #187) lets a script read the API with
	// "Authorization: Bearer <token>" instead of a session: GET and HEAD only.
	// Empty: off.
	APIToken secret.String
	// SyncMeasureIdle is how often the background sync measure looks for
	// subtitles to measure when it has nothing to do (0: off, as in tests).
	SyncMeasureIdle time.Duration
	// Lifecycle runs the background workers; the caller shuts it down on exit
	// (nil: a private one that is never shut down, as in tests).
	Lifecycle *Lifecycle
}

// Server holds the dependencies of the HTTP handlers.
type Server struct {
	settings  *settings.Service
	auth      *auth.Manager
	scanner   *scanner.Manager
	tmdb      *tmdb.Linker
	fanart    *fanart.Fetcher
	checks    *checks.Engine
	hardlinks *hardlink.Checker
	ai        *ai.Service
	webhooks  *webhook.Store
	subtitles *subtitles.Store
	reads     *fullReads
	// bg runs every background worker under one cancellable context.
	bg       *Lifecycle
	apiToken secret.String
	// imageReads are the AI readings of PGS tracks running (#104).
	imageReads imageReads
	// pgsPictures are the PGS reference captions cut out of files to show (#170).
	pgsPictures pgsPictures
	// clips are the HLS sessions of "Watch this moment" (#125).
	clips clipSessions
	batch batchRunner
	// plans prices and starts the AI translation plans (#222).
	plans planRunner
	bulk  bulkRunner
	// checkRun is the ✦ AI check job (#157).
	checkRun checkRunner
	recheck  recheckQueue
	// frame caches the slow parts of the status the UI polls (#260).
	frame statusCache
	// mux serves the API; batch actions replay its write routes.
	mux      *http.ServeMux
	opensubs *opensubtitles.Service
	// plexDownloadWait bounds the wait for a subtitle Plex downloads (default 30 s).
	plexDownloadWait time.Duration
	// plexSearchTimeout bounds Plex's subtitle search and its download
	// request (default 20 s): with its quota used up, Plex can take minutes (#88).
	plexSearchTimeout time.Duration
	// hookLimit and badHookLimit rate-limit the Plex webhook endpoint.
	hookLimit, badHookLimit *webhook.Limiter
	// fetchImage downloads a provider image to redraw.
	fetchImage FetchImageFunc
}

// New returns the root HTTP handler. Every /api route except health, version,
// the auth endpoints and the Plex webhook (authenticated by the secret in its
// URL) requires a Plex session.
func New(ui fs.FS, d Deps) http.Handler {
	s := &Server{settings: d.Settings, auth: d.Auth, scanner: d.Scanner, tmdb: d.TMDB, fanart: d.Fanart, checks: d.Checks, hardlinks: d.Hardlinks, ai: d.AI,
		fetchImage: d.FetchImage, webhooks: d.Webhooks, subtitles: d.Subtitles, opensubs: d.OpenSubtitles, plexDownloadWait: cmp.Or(d.PlexDownloadWait, 30*time.Second), plexSearchTimeout: cmp.Or(d.PlexSearchTimeout, 20*time.Second), hookLimit: d.WebhookLimit, badHookLimit: d.BadWebhookLimit, bg: cmp.Or(d.Lifecycle, NewLifecycle(context.Background())), apiToken: d.APIToken, imageReads: imageReads{jobs: map[string]*imageRead{}},
		bulk: bulkRunner{store: d.Bulk}, batch: batchRunner{wake: make(chan struct{}, 1), refWait: 30 * time.Minute, settle: 2 * time.Second}}
	s.reads = newFullReads(s.bg)
	s.resumeBatch()
	if d.SyncMeasureIdle > 0 {
		s.bg.Go(func() { s.measureSyncLoop(s.bg.Context(), d.SyncMeasureIdle) })
	}
	if s.ai != nil {
		s.ai.OnJobReady = s.jobDraft
		s.ai.Audio = s.readAudio
		s.bg.Go(func() { s.ai.RunJobs(s.bg.Context()) })
		s.startPlanRunner(s.bg.Context())
		if held := s.heldByFailedCheck(s.bg.Context()); len(held) > 0 {
			s.bg.Go(func() { s.recheckHeld(s.bg.Context(), held) })
		}
	}
	if s.fetchImage == nil {
		s.fetchImage = fetchProviderImage
	}
	okLimit, badLimit := defaultWebhookLimits()
	if s.hookLimit == nil {
		s.hookLimit = okLimit
	}
	if s.badHookLimit == nil {
		s.badHookLimit = badLimit
	}

	mux := http.NewServeMux()
	s.mux = mux
	// Public.
	mux.HandleFunc("GET /api/health", handleHealth)
	mux.HandleFunc("GET /api/version", handleVersion)
	mux.HandleFunc("GET /api/auth/me", s.handleMe)
	mux.HandleFunc("POST /api/auth/plex/start", s.handleLoginStart)
	mux.HandleFunc("POST /api/auth/plex/poll", s.handleLoginPoll)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("POST "+webhookPathPrefix+"{secret}", s.handlePlexWebhook)

	// Signed-in only.
	mux.HandleFunc("GET /api/plex/servers", s.requireSession(s.handleListServers))
	mux.HandleFunc("GET /api/plex/server", s.requireSession(s.handleGetServer))
	mux.HandleFunc("PUT /api/plex/server", s.requireSession(s.handleSelectServer))
	mux.HandleFunc("GET /api/settings", s.requireSession(s.handleListSettings))
	mux.HandleFunc("PUT /api/settings", s.requireSession(s.handleUpdateSettings))
	mux.HandleFunc("GET /api/libraries", s.requireSession(s.handleLibraries))
	mux.HandleFunc("POST /api/scans", s.requireSession(s.handleStartScan))
	mux.HandleFunc("GET /api/scans/latest", s.requireSession(s.handleLatestScan))
	mux.HandleFunc("GET /api/scans/{id}", s.requireSession(s.handleGetScan))
	mux.HandleFunc("POST /api/tmdb/test", s.requireSession(s.handleTMDBTest))
	mux.HandleFunc("POST /api/fanart/test", s.requireSession(s.handleFanartTest))
	mux.HandleFunc("POST /api/opensubtitles/test", s.requireSession(s.handleOpenSubtitlesTest))
	mux.HandleFunc("GET /api/items/{key}/tmdb/search", s.requireSession(s.handleItemSearch))
	mux.HandleFunc("PUT /api/items/{key}/tmdb", s.requireSession(s.handleSetLink))
	mux.HandleFunc("DELETE /api/items/{key}/tmdb", s.requireSession(s.handleClearLink))
	mux.HandleFunc("GET /api/checks", s.requireSession(s.handleListChecks))
	mux.HandleFunc("PUT /api/checks", s.requireSession(s.handleConfigureChecks))
	mux.HandleFunc("GET /api/items", s.requireSession(s.handleItems))
	mux.HandleFunc("GET /api/items/{key}", s.requireSession(s.handleItemDetail))
	mux.HandleFunc("GET /api/hardlinks", s.requireSession(s.handleHardlinks))
	mux.HandleFunc("POST /api/hardlinks/check", s.requireSession(s.handleCheckHardlinks))
	mux.HandleFunc("POST /api/hardlinks/ignore", s.requireSession(s.handleIgnoreHardlinks))
	mux.HandleFunc("POST /api/items/{key}/hardlinks/check", s.requireSession(s.handleCheckItemHardlinks))
	mux.HandleFunc("GET /api/items/{key}/history", s.requireSession(s.handleItemHistory))
	mux.HandleFunc("GET /api/items/{key}/file", s.requireSession(s.handleItemFile))
	mux.HandleFunc("POST /api/items/{key}/rescan", s.requireSession(s.handleRescanItem))
	mux.HandleFunc("PUT /api/libraries/{key}/target-language", s.requireSession(s.handleTargetLanguage))
	mux.HandleFunc("GET /api/items/{key}/image/{kind}", s.requireSession(s.handleImage))
	mux.HandleFunc("GET /api/items/{key}/plex-logos/image", s.requireSession(s.handlePlexLogoImage))
	mux.HandleFunc("PUT /api/items/{key}/artwork", s.requireSession(s.handleSetArtwork))
	mux.HandleFunc("PATCH /api/items/{key}", s.requireSession(s.handleEditFields))
	mux.HandleFunc("GET /api/ai/status", s.requireSession(s.handleAIStatus))
	mux.HandleFunc("POST /api/ai/test", s.requireSession(s.handleAITest))
	mux.HandleFunc("GET /api/ai/models", s.requireSession(s.handleAIModels))
	mux.HandleFunc("GET /api/ai/presets", s.requireSession(s.handlePresets))
	mux.HandleFunc("POST /api/ai/presets", s.requireSession(s.handlePresetCreate))
	mux.HandleFunc("PUT /api/ai/presets/{id}", s.requireSession(s.handlePresetUpdate))
	mux.HandleFunc("DELETE /api/ai/presets/{id}", s.requireSession(s.handlePresetDelete))
	mux.HandleFunc("GET /api/items/{key}/ai-preset", s.requireSession(s.handleItemPreset))
	mux.HandleFunc("PUT /api/items/{key}/ai-preset", s.requireSession(s.handleSetItemPreset))
	mux.HandleFunc("GET /api/items/{key}/ignore", s.requireSession(s.handleItemIgnore))
	mux.HandleFunc("PUT /api/items/{key}/ignore", s.requireSession(s.handleSetItemIgnore))
	mux.HandleFunc("DELETE /api/items/{key}/ignore", s.requireSession(s.handleSetItemIgnore))
	mux.HandleFunc("POST /api/items/{key}/ai/text", s.requireSession(s.handleAIText))
	mux.HandleFunc("POST /api/items/{key}/ai/logo", s.requireSession(s.handleAILogo))
	mux.HandleFunc("GET /api/items/{key}/ai/logos", s.requireSession(s.handleAILogos))
	mux.HandleFunc("GET /api/items/{key}/ai/logos/{id}", s.requireSession(s.handleAILogoImage))
	mux.HandleFunc("DELETE /api/items/{key}/ai/logos/{id}", s.requireSession(s.handleDeleteAILogo))
	mux.HandleFunc("PUT /api/items/{key}/kept/{field}", s.requireSession(s.handleKeepText))
	mux.HandleFunc("DELETE /api/items/{key}/kept/{field}", s.requireSession(s.handleKeepText))
	mux.HandleFunc("POST /api/kept", s.requireSession(s.handleKeepTexts))
	mux.HandleFunc("GET /api/bulk", s.requireSession(s.handleGetBulk))
	mux.HandleFunc("POST /api/bulk/texts", s.requireSession(s.handleBulkTexts))
	mux.HandleFunc("POST /api/bulk", s.requireSession(s.handleStartBulk))
	mux.HandleFunc("POST /api/bulk/apply", s.requireSession(s.handleApplyBulk))
	mux.HandleFunc("PUT /api/bulk/items/{key}", s.requireSession(s.handleEditBulkItem))
	mux.HandleFunc("DELETE /api/bulk", s.requireSession(s.handleClearBulk))
	mux.HandleFunc("GET /api/subtitles", s.requireSession(s.handleSubtitleOverview))
	mux.HandleFunc("GET /api/subtitles/check", s.requireSession(s.handleGetCheckJob))
	mux.HandleFunc("POST /api/subtitles/check", s.requireSession(s.handleStartCheckJob))
	mux.HandleFunc("DELETE /api/subtitles/check", s.requireSession(s.handleClearCheckJob))
	mux.HandleFunc("GET /api/subtitles/batch", s.requireSession(s.handleSubtitleBatch))
	mux.HandleFunc("POST /api/subtitles/batch", s.requireSession(s.handleStartSubtitleBatch))
	mux.HandleFunc("POST /api/subtitles/batch/resume", s.requireSession(s.handleResumeSubtitleBatch))
	mux.HandleFunc("POST /api/subtitles/batch/retry", s.requireSession(s.handleRetrySubtitleBatch))
	mux.HandleFunc("GET /api/subtitles/batch/items/{key}/results", s.requireSession(s.handleSubtitleBatchResults))
	mux.HandleFunc("DELETE /api/subtitles/batch", s.requireSession(s.handleClearSubtitleBatch))
	mux.HandleFunc("POST /api/items/{key}/subtitles/sync", s.requireSession(s.handleCheckSubtitleSync))
	mux.HandleFunc("POST /api/subtitles/recheck", s.requireSession(s.handleRecheckSubtitles))
	mux.HandleFunc("POST /api/subtitles/ignore", s.requireSession(s.handleIgnoreSubtitles))
	mux.HandleFunc("GET /api/items/{key}/clip/start.m3u8", s.requireSession(s.handleClipStart))
	mux.HandleFunc("GET /api/items/{key}/clip/session/{rest...}", s.requireSession(s.handleClipFile))
	mux.HandleFunc("DELETE /api/items/{key}/clip", s.requireSession(s.handleClipStop))
	mux.HandleFunc("POST /api/subtitles/delete-external", s.requireSession(s.handleDeleteExternalSubtitles))
	mux.HandleFunc("GET /api/items/{key}/subtitles", s.requireSession(s.handleSubtitles))
	mux.HandleFunc("POST /api/items/{key}/subtitles/import", s.requireSession(s.handleCreateImport))
	mux.HandleFunc("GET /api/subtitle-imports/{id}", s.requireSession(s.handleGetImport))
	mux.HandleFunc("PUT /api/subtitle-imports/{id}", s.requireSession(s.handlePatchImport))
	mux.HandleFunc("DELETE /api/subtitle-imports/{id}", s.requireSession(s.handleDeleteImport))
	mux.HandleFunc("POST /api/subtitle-imports/{id}/upload", s.requireSession(s.handleUploadImport))
	mux.HandleFunc("GET /api/items/{key}/subtitles/candidates", s.requireSession(s.handleSubtitleCandidates))
	mux.HandleFunc("POST /api/items/{key}/subtitles/validated", s.requireSession(s.handleValidateSubtitle))
	mux.HandleFunc("GET /api/items/{key}/subtitles/scores", s.requireSession(s.handleSubtitleScores))
	mux.HandleFunc("GET /api/items/{key}/subtitles/streams/{id}", s.requireSession(s.handleSubtitleLines))
	mux.HandleFunc("DELETE /api/items/{key}/subtitles/streams/{id}", s.requireSession(s.handleDeleteSubtitleStream))
	mux.HandleFunc("POST /api/subtitles/translate/plans", s.requireSession(s.handleCreatePlan))
	mux.HandleFunc("GET /api/subtitles/translate/plans/{id}", s.requireSession(s.handleGetPlan))
	mux.HandleFunc("PATCH /api/subtitles/translate/plans/{id}", s.requireSession(s.handlePatchPlan))
	mux.HandleFunc("POST /api/subtitles/translate/plans/{id}/start", s.requireSession(s.handleStartPlan))
	mux.HandleFunc("DELETE /api/subtitles/translate/plans/{id}", s.requireSession(s.handleDiscardPlan))
	mux.HandleFunc("GET /api/ai/listen-models", s.requireSession(s.handleListenModels))
	mux.HandleFunc("GET /api/items/{key}/subtitles/translate", s.requireSession(s.handleSubtitleTranslateEstimate))
	mux.HandleFunc("POST /api/items/{key}/subtitles/translate", s.requireSession(s.handleSubtitleTranslate))
	mux.HandleFunc("POST /api/items/{key}/subtitles/drafts/{id}/match", s.requireSession(s.handleSubtitleMatch))
	mux.HandleFunc("GET /api/items/{key}/subtitles/drafts/{id}/fix", s.requireSession(s.handleSubtitleFixEstimate))
	mux.HandleFunc("POST /api/items/{key}/subtitles/drafts/{id}/fix", s.requireSession(s.handleSubtitleFix))
	mux.HandleFunc("POST /api/items/{key}/subtitles/drafts/{id}/fix/undo", s.requireSession(s.handleSubtitleFixUndo))
	mux.HandleFunc("GET /api/items/{key}/subtitles/drafts/{id}/ai", s.requireSession(s.handleSubtitleDraftReview))
	mux.HandleFunc("POST /api/items/{key}/subtitles/drafts", s.requireSession(s.handleCreateSubtitleDraft))
	mux.HandleFunc("GET /api/items/{key}/subtitles/drafts/{id}", s.requireSession(s.handleGetSubtitleDraft))
	mux.HandleFunc("PATCH /api/items/{key}/subtitles/drafts/{id}", s.requireSession(s.handleEditSubtitleDraft))
	mux.HandleFunc("DELETE /api/items/{key}/subtitles/drafts/{id}", s.requireSession(s.handleDeleteSubtitleDraft))
	mux.HandleFunc("POST /api/items/{key}/subtitles/drafts/{id}/align", s.requireSession(s.handleAlignSubtitleDraft))
	mux.HandleFunc("POST /api/items/{key}/subtitles/drafts/{id}/save", s.requireSession(s.handleSaveSubtitle))
	mux.HandleFunc("POST /api/items/{key}/subtitles/drafts/{id}/keep", s.requireSession(s.handleKeepSubtitle))
	mux.HandleFunc("GET /api/items/{key}/subtitles/pgs/{stream}", s.requireSession(s.handlePGSText))
	mux.HandleFunc("POST /api/items/{key}/subtitles/pgs/{stream}", s.requireSession(s.handlePGSRead))
	mux.HandleFunc("GET /api/items/{key}/subtitles/pgs/{stream}/pictures/{n}", s.requireSession(s.handlePGSPicture))
	mux.HandleFunc("GET /api/items/{key}/subtitles/pgs/{stream}/caption", s.requireSession(s.handlePGSCaption))
	mux.HandleFunc("PATCH /api/items/{key}/subtitles/pgs/{stream}/lines/{n}", s.requireSession(s.handlePGSFix))
	mux.HandleFunc("GET /api/items/{key}/subtitles/drafts/{id}/file", s.requireSession(s.handleSubtitleFile))
	mux.HandleFunc("POST /api/items/{key}/lab/estimate", s.requireSession(s.handleLabEstimate))
	mux.HandleFunc("POST /api/items/{key}/lab/runs", s.requireSession(s.handleLabRun))
	mux.HandleFunc("GET /api/lab/runs", s.requireSession(s.handleLabRuns))
	mux.HandleFunc("GET /api/lab/runs/{id}", s.requireSession(s.handleLabRunDetail))
	mux.HandleFunc("GET /api/jobs", s.requireSession(s.handleJobs))
	mux.HandleFunc("GET /api/status", s.requireSession(s.handleStatus))
	mux.HandleFunc("GET /api/jobs/{id}", s.requireSession(s.handleJob))
	mux.HandleFunc("GET /api/jobs/batch/{batch}", s.requireSession(s.handleJobGroup))
	mux.HandleFunc("POST /api/jobs/{id}/cancel", s.requireSession(s.handleCancelJob))
	mux.HandleFunc("POST /api/jobs/{id}/retry", s.requireSession(s.handleRetryJob))
	mux.HandleFunc("POST /api/jobs/retry", s.requireSession(s.handleRetryJobs))
	mux.HandleFunc("GET /api/webhooks/plex", s.requireSession(s.handleWebhookInfo))
	mux.HandleFunc("POST /api/webhooks/plex/rotate", s.requireSession(s.handleRotateWebhook))
	mux.HandleFunc("GET /api/release-notes", s.requireSession(handleReleaseNotes))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.Handle("/", spaHandler(ui))
	s.resumeBulk() // after the routes: an apply replays them
	return mux
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, version.Get())
}

// handleReleaseNotes returns the embedded release notes newer than ?since=
// and not newer than the running version (none for a dev build).
func handleReleaseNotes(w http.ResponseWriter, r *http.Request) {
	current := version.Get().Version
	writeJSON(w, http.StatusOK, map[string]any{
		"current":  current,
		"repo_url": releasenotes.RepoURL,
		"releases": releasenotes.Between(releasenotes.All(), r.URL.Query().Get("since"), current),
	})
}

// spaHandler serves static files and falls back to index.html so that
// client-side routes work on reload.
func spaHandler(ui fs.FS) http.Handler {
	files := http.FileServer(http.FS(ui))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if _, err := fs.Stat(ui, name); errors.Is(err, fs.ErrNotExist) {
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(proxySafe(status))
	_ = json.NewEncoder(w).Encode(v)
}

// proxySafe answers a failure on Plex's (or another service's) side, 502
// or 504, as 424 Failed Dependency: a reverse proxy such as Cloudflare
// replaces a 502 or 504 from the origin with its own HTML page, and the
// error message is lost (#107).
func proxySafe(status int) int {
	if status == http.StatusBadGateway || status == http.StatusGatewayTimeout {
		return http.StatusFailedDependency
	}
	return status
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
