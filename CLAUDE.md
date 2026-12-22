# CLAUDE.md

Guidance for Claude (and humans) working in this repository.

## Project

**Metadatarr** audits the metadata of a Plex Media Server (artwork, logos,
languages, text fields) and links each item to TMDB. Its first use case is
finding media that have no logo, and showing which ones TMDB can supply a logo for.
The full product spec is in [`docs/SPEC.md`](docs/SPEC.md). Read it before
starting a feature, and update it when a decision changes.

AI calls (`internal/ai`) also follow an explicit click and are never made during
a scan; an AI draft only fills the text field, and an AI logo is only stored until
the user applies it.

Metadatarr writes to Plex only from the item edit routes
(`internal/server/edit.go`, spec §8 "Editing in Plex") and the subtitle editor's
save route (`internal/server/subtitles.go`: the subtitle upload, then restoring
the subtitle selection Plex changes) and its "Use this one" on a Plex search
result (`internal/server/subtitle_sources.go`: `PUT …/subtitles?key=` makes Plex
download it, a transient download is uploaded as the item's own track (#71), then the
selection is restored) and its deletion of an external subtitle
(`internal/server/subtitles.go`: `DELETE /library/streams/{id}`, external tracks only,
after a confirmation) and the list's batch delete of external subtitles (`internal/server/subtitle_delete.go`:
`DELETE /library/streams/{id}` for the selected items' external tracks, after the dialog's
red button, #115), on an explicit user action. The batch fix
of missing subtitles (`internal/server/subtitle_batch.go`) only prepares drafts in the
background (read-only for Plex), except when started with Plex search (#65, its own confirmed
click): Plex downloads results onto the item, a file already in sync stays (uploaded as the item's own
track when Plex's copy is transient), any other is dropped by Plex or deleted
again (`DELETE /library/streams/{id}`) and only its aligned draft is kept; Review writes them through that same save
route, after the user's "Write to Plex" click. Batch actions from the lists
(`internal/server/bulk.go`: library table selection)
prepare their changes in the background without writing (AI text actions ask the model),
then, after a click on "Write N … to Plex" on `/review/batch`, replay those same item
routes (artwork, fields, TMDB link) for the checked rows; subtitle drafts are written from
Review through the save route (#136). Scans and the
background sync measure stay read-only. One batch writes without a review per file (#84, #94,
spec §8 "AI checks score"): a Find subtitles run set to "Write good matches to Plex"
(`internal/server/subtitle_batch.go`, `mode: "ai_checks"`) uploads each subtitle scoring 85 or
more, the plan's Start being the confirmation; the iOS app (`metadatarr/metadatarr-ios`) does the same. AI translations started from the list's plan with `auto_write` (#119, `internal/server/subtitle_ai.go`
`autoWriteTranslation`) are uploaded the same way when their AI checks score (share of unflagged lines)
reaches that minimum; those held before #203 by an AI check that never answered are checked again once at
start-up and written the same way (#205, `recheckHeld`). A subtitle made from the audio (#239, `internal/server/subtitle_audio.go`, `internal/ai/audio_job.go`) is
uploaded the same way when its AI checks score reaches that minimum (the plan's Start is the confirmation; its
"send every one to Review" box turns it off); the audio is read through Plex's transcoder (a read-only
session, stopped at the end) and sent to OpenRouter on a click only. The import of a season's subtitle files (#253, `internal/server/subtitle_import.go`) uploads each confirmed file as the episode's own track (`uploadDraft`) when the dialog's Upload button is clicked, and deletes an old external track only when the user chose "Replace". Do not add other writes unless an issue asks for it.

## Layout

```
cmd/metadatarr/     entrypoint (HTTP server, `healthcheck` and `version` subcommands)
internal/server/    HTTP API (/api/...) + SPA handler
internal/store/     SQLite open + embedded migrations (migrations/NNNN_name.sql)
internal/settings/  typed settings registry (env > db > default)
internal/secret/    secret.String: a token type that prints as [REDACTED]
internal/plex/      plex.tv client (PIN sign-in, resources), Plex Media Server client
                    (sections, paged items, details, children, collections)
internal/plex/plextest/  fake plex.tv and fake Plex Media Server (with library data) for tests
internal/auth/      sign-in flow, sessions, admin rule, server selection
internal/scanner/   background library scans (Plex -> SQLite snapshot, then TMDB phase), debounced
                    incremental rescans of single items (Plex webhooks)
internal/tmdb/      TMDB client (throttle, retries), linker, entity cache, item queries
internal/tmdb/tmdbtest/  fake TMDB API for tests
internal/fanart/    fanart.tv client (throttle, retries), logo fetcher + cache (scan phase 3)
internal/fanart/fanarttest/  fake fanart.tv API for tests
internal/ai/        OpenRouter client (throttle, retries, Batch API), model list cache, text drafts and AI
                    logos from a reference image, with background removal (on demand only),
                    subtitle translation jobs (pipeline.go: steps and checks; jobs.go: store, worker),
                    translation lab runs and chrF (lab.go)
internal/ai/aitest/ fake OpenRouter API (models, chat, batches, web citations) and a pipeline
                    translator for tests
internal/webhook/   Plex webhooks: URL secret, multipart payload parsing, event -> item, rate limiter
internal/webhook/webhooktest/  recorded-shape Plex payloads (testdata) encoded as Plex sends them
internal/hardlink/  files without a hard link (#287): reads size and link count only, when the library
                    folders are mounted read-only; nothing is written
internal/bulk/      the list batch action (#59) kept in SQLite, row by row, so a restart resumes it
internal/checks/    check catalog, engine (scores, results), item listing + library summary
internal/subtitles/ subtitles of an item: SRT/VTT/ASS parsing and encoding detection, alignment
                    (FFT offset, frame-rate ratio, split fit), quality score and issues, drafts,
                    MKV/MP4 text-track demuxers, MKV PGS timing (embedded references) and PGS
                    pictures (pgsimage.go, read by AI on a click, #104),
                    candidate ranking
internal/opensubtitles/  OpenSubtitles.com client (throttle, retries, login, quota), movie hash,
                    search cache (subtitle candidates, on demand only)
internal/opensubtitles/opensubtitlestest/  fake OpenSubtitles.com API for tests
internal/version/   build info injected via -ldflags
internal/releasenotes/  GitHub release notes embedded at release time (releases.jsonl), parsed for the UI
web/                SvelteKit 3 + Svelte 5 + Tailwind 4 SPA (adapter-static)
web/embed.go        go:embed of web/build into the binary
docs/SPEC.md        product specification
specs/<issue>-<slug>/  Spec Kit feature folders (spec, plan, tasks, storyboard)
.specify/           Spec Kit: constitution (memory/), templates, scripts
.claude/skills/speckit-*/  Spec Kit slash commands for Claude Code
```

## Commands

```bash
make web      # npm ci + build the SPA into web/build (needed before go build for a real UI)
make build    # static binary -> bin/metadatarr
make run      # build and run on :8787
make test     # go test -race + svelte-check
make lint     # gofmt + go vet (CI also runs golangci-lint)
make docker   # multi-arch buildx build
cd web && npm run dev   # Vite dev server; proxies /api to :8787
```

## Testing changes in the app (mandatory)

Automated tests keep using the fakes (see Engineering conventions). On top of
`make test`, every change is tried by hand in the running app:

1. **Always on the Metadatarr server first**, with real data and real API
   access: the `metadatarr` entry in `.claude/launch.json` (`make run`,
   http://localhost:8787, database `config/metadatarr.db` with the real Plex
   server, libraries and API keys). Run `make web` first so the UI is current
   (`make run` rebuilds the binary); if a server from an older build is already
   running on 8787, restart it.
2. **The fake servers only as a fallback**: the `dev-harness` entry (port 8788,
   `internal/server/zz_devharness_test.go`, fake Plex/TMDB/OpenRouter) when the
   Metadatarr server isn't available (no config, Plex unreachable, not signed
   in) or lacks the API key a change needs. Extend the harness when it lacks
   the data to show the change.
3. Real data means real calls: stay read-only unless trying a write is the
   point, and ask before writing to Plex or making calls that cost money or
   quota (AI, OpenSubtitles downloads). New migrations apply to the real
   database: say so.
4. Say in the PR's "How it was tested" which server was used, and why when it
   was the fallback.

## Spec-driven development (mandatory for features)

The project uses [GitHub Spec Kit](https://github.com/github/spec-kit) (v1.5.0).
Its constitution, [`.specify/memory/constitution.md`](.specify/memory/constitution.md),
holds the project's principles; read it before planning a feature. Use the flow
for `feat` work and any change to Plex writes, checks or scoring, or the UI;
small fixes, docs and chores may go straight from issue to code.

1. Issue first (see Workflow rules), then the branch `<type>/<issue>-<slug>`.
2. `/speckit-specify SPECIFY_FEATURE_DIRECTORY=specs/<issue>-<slug> <what and why>`
   (the folder is numbered after the issue, not the default `001`).
3. `/speckit-clarify` when anything is unclear.
4. **UI change: storyboard first.** Every change a user can see in `web/` is
   shown to the maintainer as mockups or screenshots of each screen and state,
   and approved, before any UI code is written. Tasks list the storyboard and
   its approval first; `/speckit-implement` stops before UI tasks without it.
5. `/speckit-plan` (fill in the Constitution Check), `/speckit-tasks`,
   `/speckit-analyze`, then `/speckit-implement`.
6. Fold every settled decision into `docs/SPEC.md` in the same PR: it stays
   the product's single source of truth, and the feature folder ships with the code.

Upgrade Spec Kit with `specify integration upgrade claude` (pin the version:
`uv tool install specify-cli --from git+https://github.com/github/spec-kit.git@vX.Y.Z`),
then check that the constitution and this section still agree.

## Workflow rules (mandatory)

1. **Issue first, always.** Every change, however small, starts from a GitHub
   issue. Use the Feature or Bug template. If no issue exists for the work,
   create one before writing code.
2. **Branch per issue:** `<type>/<issue-number>-<short-slug>`,
   e.g. `feat/12-plex-pin-login`, `fix/31-tmdb-rate-limit`.
3. **Conventional Commits** for commits and for the **PR title** (CI lints it).
   Types: `feat`, `fix`, `perf`, `refactor`, `docs`, `test`, `build`, `ci`,
   `chore`, `revert`. Optional scope: `plex`, `tmdb`, `checks`, `scanner`, `ui`,
   `api`, `docker`.
4. **The PR body must contain `Closes #<issue>`** (CI enforces this). Fill in the PR template.
5. **CI must be green** before merging. `main` is protected, and PRs are
   **squash-merged**, so the PR title becomes the commit on `main`.
6. Never push directly to `main`. Never rewrite `main` history.

## Versioning & releases

- **Semantic Versioning**, fully automated by **semantic-release**
  (`.releaserc.json`, `.github/workflows/release.yml`).
- On every push to `main`, the release workflow first runs CI (`ci.yml`, called as a
  reusable workflow) on that commit and releases only if it passes. The squashed
  commit decides the bump:
  - `fix:` / `perf:` → patch
  - `feat:` → minor
  - `feat!:` / `fix!:` or a `BREAKING CHANGE:` footer → major
  - `docs`, `chore`, `ci`, `test`, `refactor`, `build` → no release
- When a release is cut, the workflow tags `vX.Y.Z`, publishes GitHub Release
  notes, and pushes `ghcr.io/metadatarr/metadatarr` with the tags `X.Y.Z`, `X.Y`, `X`
  (`X` only from 1.0 on) and `latest`, for `linux/amd64`, `linux/arm64` and `linux/arm/v7`.
- Do not edit versions by hand. There is no version file: the version is
  injected into the binary at build time.

## Engineering conventions

- **Keep the image tiny** (currently ~17 MB, `FROM scratch`; target < 25 MB). `CGO_ENABLED=0`
  always. Use a pure-Go SQLite driver (`modernc.org/sqlite`). Justify every new
  Go dependency in the PR, and prefer the standard library (`net/http`,
  `log/slog`, `encoding/json`).
- The image has no shell. Anything the container needs at runtime must be in
  the Go binary (see the `healthcheck` subcommand).
- Cross-compile with `GOOS/GOARCH/GOARM` from `$BUILDPLATFORM`. Don't add `RUN`
  steps to the final stage (that would require QEMU).
- Config comes from env vars prefixed `METADATARR_` (plus `TMDB_TOKEN`), with
  UI settings persisted in SQLite under `/config`. New settings are added to
  `settings.Definitions`. An env var always wins and makes the setting read-only.
- Schema changes go in a new `internal/store/migrations/NNNN_name.sql` file.
  Never edit a migration that has already been released.
- **Secrets:** never log Plex, TMDB, fanart.tv, OpenRouter or OpenSubtitles keys and never return them from the
  API. Redact them in errors. Hold them as `secret.String` (it prints as
  `[REDACTED]` everywhere) and call `Reveal()` only where the token is sent.
- Be gentle with external APIs: throttle TMDB requests, retry 429/5xx with
  backoff, and cache responses in SQLite.
- Go: table-driven tests and `httptest` for the API. Use fake Plex/TMDB servers
  in tests and never call the real services.
- Frontend: Svelte 5 runes (`$state`, `$effect`, `$props`) and TypeScript.
  SvelteKit 3 config lives in `vite.config.ts` (`sveltekit({...})`), not in
  `svelte.config.js`. The app is a pure SPA (`ssr = false`) served by the Go binary.
- UI rules (#257, spec §8): one `btn-main` per screen; a problem is shown with its next step; plain words; color
  only for a status, with its label; every page works at 360 px. Build with the parts there are: the tokens and
  `btn`, `field`, `panel` in `web/src/app.css`, and `Screen`, `Dialog`, `Menu`, `StatusChip`, `SettingRow` in
  `web/src/lib/components/`. Delete what a change replaces: unused locals fail `svelte-check`.
- SvelteKit 3 uses `#lib` (Node subpath imports declared in `web/package.json`)
  instead of `$lib`. Import with explicit extensions: `#lib/api.ts`,
  `#lib/session.svelte.ts`, `#lib/components/Login.svelte`.
- A new check is one entry in `checks.Catalog` (pure function of `checks.Input`)
  with its cases (at least one pass and one fail) in the shared fixtures
  `internal/checks/testdata/shared/checks.json`, whose catalog section is
  updated too (`TestSharedFixtures` prints it). Document it in the spec §8
  table. A change to a check or to the score updates those fixtures: the iOS
  app (`metadatarr/metadatarr-ios`) runs the same file.
- New API routes are protected by default: wrap them in `s.requireSession(...)`.
  Only `health`, `version`, `auth/*` and the Plex webhook (`POST /api/webhooks/plex/{secret}`,
  authenticated by its secret and rate-limited) are public.
