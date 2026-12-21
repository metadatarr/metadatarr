// Command metadatarr audits Plex metadata against TMDB.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/auth"
	"github.com/metadatarr/metadatarr/internal/bulk"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/opensubtitles"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/scanner"
	"github.com/metadatarr/metadatarr/internal/secret"
	"github.com/metadatarr/metadatarr/internal/server"
	"github.com/metadatarr/metadatarr/internal/settings"
	"github.com/metadatarr/metadatarr/internal/store"
	"github.com/metadatarr/metadatarr/internal/subtitles"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/version"
	"github.com/metadatarr/metadatarr/internal/webhook"
	"github.com/metadatarr/metadatarr/web"
)

func main() {
	addr := envOr("METADATARR_ADDR", ":8787")

	// `metadatarr healthcheck` is used by the Docker HEALTHCHECK because the
	// scratch image has no shell or curl.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck(addr))
	}
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version.Version)
		return
	}

	var level slog.LevelVar
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: &level})))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	configDir := envOr("METADATARR_CONFIG_DIR", "config")
	if err := os.MkdirAll(configDir, 0o750); err != nil {
		slog.Error("cannot create config directory", "dir", configDir, "err", err)
		os.Exit(1)
	}
	dbPath := filepath.Join(configDir, store.FileName)
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		slog.Error("cannot open database", "err", err)
		os.Exit(1)
	}
	defer func() { _ = db.Close() }()

	st := settings.New(db)
	if lvl, err := st.Get(ctx, settings.KeyLogLevel); err == nil {
		_ = level.UnmarshalText([]byte(lvl))
	}

	am := auth.NewManager(db, plex.NewClient, nil)
	sm, err := scanner.NewManager(ctx, db, am.ServerClient)
	if err != nil {
		slog.Error("cannot start scanner", "err", err)
		os.Exit(1)
	}
	defer sm.Close()
	linker := tmdb.NewLinker(db, func(ctx context.Context) (secret.String, error) {
		return st.GetSecret(ctx, settings.KeyTMDBToken)
	})
	sm.Linker = linker
	fetcher := fanart.NewFetcher(db, func(ctx context.Context) (secret.String, secret.String, error) {
		api, err := st.GetSecret(ctx, settings.KeyFanartAPIKey)
		if err != nil {
			return "", "", err
		}
		client, err := st.GetSecret(ctx, settings.KeyFanartClientKey)
		return api, client, err
	})
	// Shows Plex knows only by their TMDB ID: ask TMDB for the TVDB ID.
	fetcher.TVDB = func(ctx context.Context) (fanart.TVDBFunc, error) {
		c, err := linker.Client(ctx)
		if errors.Is(err, tmdb.ErrNoToken) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		return func(ctx context.Context, tmdbID int64) (string, error) {
			id, err := c.TVDBID(ctx, tmdbID)
			if errors.Is(err, tmdb.ErrNotFound) {
				return "", nil
			}
			return id, err
		}, nil
	}
	sm.Fanart = fetcher
	engine := checks.NewEngine(db)
	sm.Checker = engine

	apiToken := secret.String(os.Getenv("METADATARR_API_TOKEN")) // #187: read-only, GET only
	if n := len(apiToken.Reveal()); n > 0 && n < 32 {
		slog.Warn("METADATARR_API_TOKEN ignored: use at least 32 characters")
		apiToken = ""
	}
	srv := &http.Server{
		Addr: addr,
		Handler: server.New(web.FS(), server.Deps{Settings: st, Auth: am, Scanner: sm, TMDB: linker, Fanart: fetcher, Checks: engine,
			AI: ai.NewService(db, ai.SettingsConfig(st)), Webhooks: webhook.NewStore(db), Subtitles: subtitles.NewStore(db), Bulk: bulk.NewStore(db),
			OpenSubtitles: opensubtitles.NewService(db, opensubtitles.SettingsConfig(st), "Metadatarr v"+version.Version),
			APIToken:      apiToken, SyncMeasureIdle: 2 * time.Minute}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		slog.Info("starting metadatarr", "version", version.Version, "addr", addr, "db", dbPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown failed", "err", err)
	}
}

func healthcheck(addr string) int {
	host := addr
	if len(host) > 0 && host[0] == ':' {
		host = "127.0.0.1" + host
	}
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + host + "/api/health")
	if err != nil {
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
