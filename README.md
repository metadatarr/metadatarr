<p align="center">
  <img src="web/static/favicon.svg" alt="Metadatarr logo" width="120">
</p>

# Metadatarr

Audit your **Plex** library metadata against **TMDB**.

Metadatarr connects to your Plex Media Server, links every movie, show and
collection to The Movie Database, and shows where the metadata falls short:
missing **logos**, posters or backgrounds in the wrong language, empty summaries,
missing audio or subtitle languages, and more. For each gap it tells you whether
TMDB has what's missing.

> 🚧 Early development. See the [spec](docs/SPEC.md) and the
> [issues](https://github.com/metadatarr/metadatarr/issues) for the roadmap.

## Highlights (planned for v1)

- Sign in with your Plex account (plex.tv)
- Movies, TV shows (and seasons) and collections
- Each item linked to TMDB (via Plex GUIDs, with a confirmable search fallback)
- Configurable checks with a health score per item
- A **"Missing logo"** view: which items TMDB can fix, in your language, with previews
- Optionally, a **"No hard link"** view: films and episodes that take their own space
- Rescans triggered by Plex webhooks, plus manual scans
- A tiny multi-arch Docker image (~17 MB, `amd64` / `arm64` / `arm/v7`)

## Run with Docker

```bash
docker run -d --name metadatarr \
  -p 8787:8787 \
  -v ./config:/config \
  -e TMDB_TOKEN=<your TMDB API read access token> \
  ghcr.io/metadatarr/metadatarr:latest
```

Then open http://localhost:8787 and sign in with the Plex account that **owns**
your server. On first run, you pick the server. Your account then becomes the
admin, and from then on only it can sign in.

> Put Metadatarr behind HTTPS (reverse proxy) if you expose it outside your LAN.
> The session cookie is marked `Secure` automatically when `X-Forwarded-Proto: https` is set.

| Variable | Default | Description |
|---|---|---|
| `METADATARR_ADDR` | `:8787` | Listen address |
| `METADATARR_CONFIG_DIR` | `./config` (`/config` in Docker) | Data directory (SQLite) |
| `METADATARR_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `METADATARR_API_TOKEN` | — | Optional read-only API token (32+ characters): `Authorization: Bearer <token>` reads `/api` (GET only) without signing in |
| `TMDB_TOKEN` | — | TMDB v4 read access token |
| `METADATARR_FANART_API_KEY` | — | Optional fanart.tv project API key (second logo source) |
| `METADATARR_FANART_CLIENT_KEY` | — | Optional fanart.tv personal key (newer artwork sooner) |
| `METADATARR_OPENROUTER_API_KEY` | — | Optional OpenRouter key: AI drafts of missing text |
| `METADATARR_OPENROUTER_BASE_URL` | `https://openrouter.ai/api/v1` | OpenAI-compatible API root |
| `METADATARR_ART_LANGS_POSTER` / `_BACKGROUND` / `_LOGO` / `_SQUARE` | all | Item page artwork languages per kind, e.g. `fr,en,none` (`none` = no text) |
| `METADATARR_AI_MODEL_TRANSLATE` | `google/gemini-3.1-flash-lite` | Model that translates TMDB's text |
| `METADATARR_AI_MODEL_WEB` | `openai/gpt-4.1-mini` | Model that writes a description from a web search |
| `METADATARR_AI_MODEL_DRAFT` | same as translation | Model for drafts from the metadata only |
| `METADATARR_AI_MODEL_LOGO` | `google/gemini-2.5-flash-image` | Image model for AI logos: upscaled, translated or from the poster (`off` to disable) |
| `METADATARR_AI_MODEL_SUBTITLE` | same as translation | Subtitles: model that checks a subtitle matches the film, and the default of the translation steps |
| `METADATARR_AI_MODEL_SUBTITLE_PREPARE` / `_TRANSLATE` / `_REVIEW` / `_ESCALATE` | the Saver mix's | Subtitle translation: model of each step (`off` skips it) |
| `METADATARR_AI_SUBTITLE_MIX` | `saver` | `saver`: a step with no model of its own uses Claude Sonnet 5.5 (prepare, review, escalate) or Claude Haiku 5.5 (translate); `custom`: the subtitle model |
| `METADATARR_AI_SUBTITLE_REVIEW_SCOPE` | `doubtful` | Review step: `doubtful` (doubtful cues only), `flagged` (every flagged cue and 1 in 20) or `all` |
| `METADATARR_AI_REASONING_SUBTITLE_PREPARE` / `_TRANSLATE` / `_REVIEW` / `_ESCALATE` | `low` / `none` / `none` / `none` | Reasoning effort of each step: `default`, `none`, `low`, `medium` or `high` |
| `METADATARR_SUBTITLE_REFERENCE_LANGS` | `en` | Subtitles: languages the timing comes from, in order of preference |
| `METADATARR_SUBTITLE_SYNC_THRESHOLD` | `80` | Subtitles: sync quality (0-100) below which saving needs an override |
| `METADATARR_OPENSUBTITLES_API_KEY` | — | Optional OpenSubtitles.com API key: searched for subtitles, by file hash first |
| `METADATARR_OPENSUBTITLES_USERNAME` | — | Optional OpenSubtitles.com login (with the password): downloads count on your account, quota shown |
| `METADATARR_OPENSUBTITLES_PASSWORD` | — | OpenSubtitles.com password |
| `METADATARR_AI_WEB_SEARCH` | `on` | `on` or `off`: let AI drafts search the web |
| `METADATARR_AI_WEB_MAX_RESULTS` | `5` | Web results per search (1-10) |

Every variable except `METADATARR_ADDR`, `METADATARR_CONFIG_DIR` and `METADATARR_API_TOKEN` can also be set
in the UI (the translation steps in their presets, which these variables only start). When a variable is set in the environment, it wins and the UI shows that
setting as read-only.

### Files without a hard link (optional)

To find films and episodes that were copied instead of hard linked (from a
torrent), Metadatarr must see your media files. Mount each folder of your Plex
libraries **read-only, at the same path as in Plex**:

```yaml
volumes:
  - /your/folder/for/films:/media/films:ro
  - /your/folder/for/series:/media/series:ro
```

Settings → Connections → Media files shows the exact lines for your server, and
which folders were found. Only each file's size and number of links are read,
never its content. The container's user must be able to go through the folders.
Some network shares report every file as not linked: remove the lines then.

## Development

Requirements: Go 1.26+ and Node 22+.

```bash
make web    # build the frontend
make run    # build and start the server on :8787
cd web && npm run dev   # hot-reload UI (proxies /api to :8787)
```

### Browser tests

From `web/`, run these commands to exercise the production build on desktop
and phone layouts. Playwright starts a local preview on port 4173. The tests
supply synthetic API responses, so no Go server or provider account is needed.

```bash
npm ci
npx playwright install --with-deps --only-shell chromium
npm run build
npm run test:browser
```

With a compatible system Chromium, skip the browser install and use
`CHROMIUM_PATH=/usr/bin/chromium npm run test:browser`. Rebuild after UI changes.

Contributions follow the workflow in [CLAUDE.md](CLAUDE.md): an issue first,
Conventional Commits, and CI passing. Releases are automated with semantic-release.

## License

[MIT](LICENSE)
