# Metadatarr — Product Specification

> Living document. Decisions below come from the initial "grill me" design session.
> Change them through an issue + PR like any other change.

## 1. Vision

Metadatarr connects to a **Plex Media Server**, audits the metadata of every
movie, show and collection, and links each item to **The Movie Database (TMDB)**.
It tells you which items have problems (no logo, poster in the wrong language,
missing summary, no French audio, ...) and, when possible, whether TMDB has
the missing data.

**Main use case:** *"Show me every item in my libraries that has no logo, and
tell me which ones have a logo available on TMDB, ideally in my language."*

## 2. Scope

| Area | v1 (audit) | Later |
|---|---|---|
| Read Plex metadata | ✅ | |
| Link items to TMDB | ✅ | |
| Health checks and scoring | ✅ | |
| Preview TMDB artwork candidates | ✅ | |
| fanart.tv as a second logo source (optional) | ✅ (#52) | posters, backgrounds, clearart |
| Logos Plex's own agents offer | ✅ (#51) | posters, backgrounds |
| Write fixes back to Plex, one item at a time (artwork, text) | ✅ (#11) | |
| AI drafts of missing text through OpenRouter (optional) | ✅ (#67) | |
| AI logos: upscaled, translated, or from the poster (optional) | ✅ (#67) | posters, backgrounds |
| Subtitle studio: align, edit and upload a target-language subtitle (movies, episodes) | ✅ (#105 user file, #108 Plex search and OpenSubtitles.com, #110 embedded MKV/MP4 text tracks, #114 Plex voice-activity sync, #21 episodes, #20 AI translation and match check, #40 translation in steps as jobs, OpenRouter Batch API, #42 translation lab) | |
| Batch actions from the lists (e.g. every fixable missing logo), after a review | ✅ (#59) | |
| Music / photo libraries | ❌ | not planned (TMDB doesn't cover them) |

Metadatarr writes to Plex **only** after an explicit user action; scans and
the background sync measure never write. The writes (all listed under
"Editing in Plex" in §8):

- one item at a time: artwork, text, TMDB link, a subtitle saved from the
  subtitle studio, a Plex search result tried there ("Try this one"), an
  external subtitle deleted after a confirmation;
- batch actions from the lists (#59), after the review page's confirmation,
  and the batch delete of external subtitles (#115), after its red button;
- **without a review per file**, the plan's Start being the confirmation:
  a Find subtitles batch (§8) writes each file whose AI checks score reaches
  `subtitle_ai_checks_min` (default 85, #84, #94, #102; the iOS app does the
  same), and, with Plex search as its source (#65), lets Plex download results
  onto the item and deletes the ones that don't fit; AI translations started
  from the list's plan are uploaded when they pass the AI checks (#119).

**Skipping videos by audio** (#145): the setting `subtitle_skip_audio`
(`METADATARR_SUBTITLE_SKIP_AUDIO`, off by default) skips a video with an audio
track in its library's language: its row state is `skipped_audio`, outside the
list's "Needs attention" filter and Find subtitles, and not sync-measured; the
list shows it under "Ignored" (#195; formerly "Skipped"). Only rows that would need attention
are skipped: a subtitle in sync or validated, forced-only, work in flight
and a waiting draft keep their state.

**Show status bar (#213).** Each show row on `/subtitles` has a bar of all its
episodes (ignored left out, whatever the state filter or search), parts sized by
share, at least 5 px, separated by a 2 px outline: green in sync, red to fix
(no subtitle, out of sync, ✦ AI check under the minimum), blue in progress or
waiting for review, amber warnings (no reference, forced only, not measured,
no subtitle with that audio). A label names the worst part ("N to fix" > "N in
progress / to review" > the warning > "✓ All in sync"); hovering gives the
count of each state. It replaces the former "N episodes" / "N to fix" pill
(the count stays on the row's second line); movie rows keep their badge. The
page's in-sync summary bar uses the same colours. Spec: `specs/213-show-status-bar`.

**Ignoring a show or a movie** (#195, storyboard 15): **Ignore…** in the
list's selection bar (after a confirmation, with Undo in a toast) or the
"Subtitles for this show/movie" box on its page ignores a show or a movie for
subtitles (table `subtitle_ignores`, Metadatarr only, nothing written to Plex).
A show is ignored whole, its episodes added later too; an episode or a season
page says "Ignored with the show". Its rows get the state `ignored` (work in
flight and a waiting draft keep theirs): out of every filter but *Ignored* and
*All*, out of the counts and the in-sync bar ("N items · ⊘ M ignored"), left out
by Find subtitles, the AI check job and Re-check, and not sync-measured. The
*Ignored* filter (formerly *Skipped*) lists them with the rows the audio
setting skips ("Ignored · French audio"); Stop ignoring there or on the page
undoes it. Routes: `GET`/`PUT`/`DELETE /api/items/{key}/ignore`, `POST
/api/subtitles/ignore` `{"keys": […], "ignore": true|false}`.

**Subtitles go through the Plex API, with no media mount** (#105): Plex
accepts uploads, serves sidecar subtitles as SRT, and answers `Range`
requests on media parts (§7). The mount + path-mapping fallback the issue
considered is not needed.

## 3. Deployment model

- Self-hosted, **single user**, runs next to Plex (like the *arr apps).
- One Docker image published to **GHCR**: `ghcr.io/metadatarr/metadatarr`.
- Architectures: `linux/amd64`, `linux/arm64`, `linux/arm/v7`.
- Image size: as small as possible: a static Go binary on `scratch` (target < 25 MB).
- State: a local **SQLite** database in the `/config` volume (pure-Go driver, no CGO).
- Configuration: environment variables plus settings in the UI (persisted in SQLite).

## 4. Authentication

### Plex — plex.tv login only
- The user signs in with the **plex.tv PIN flow**: Metadatarr creates a PIN, opens
  `app.plex.tv/auth` in a popup, and polls the PIN until the user approves it.
  The PIN is tied to the browser that started it by a short-lived `HttpOnly` cookie.
- **Setup mode:** until a server is selected, any Plex account can sign in. It can
  only pick a server **it owns**. That account becomes the instance's **admin**,
  and all other sessions are revoked.
- **After setup**, only the admin account can sign in. Other Plex accounts get
  `403`. Allowing extra Plex users is a possible later feature.
- Server connection: every connection plex.tv lists for the server is tested
  through `/identity` (the machine ID must match). The best one that works is
  kept: local before remote before relay, https before http.
- UI sessions: a random 256-bit token in an `HttpOnly`, `SameSite=Lax` cookie
  (`Secure` behind HTTPS or with `X-Forwarded-Proto: https`). Only its SHA-256
  is stored in SQLite. Sessions last 30 days.
- Every `/api/*` route requires a session except `health`, `version`, `auth/*`
  and the Plex webhook (`POST /api/webhooks/plex/{secret}`, §9).
- **Read-only API token** (#187, optional): with `METADATARR_API_TOKEN` set (env
  var only, 32 characters or more; a shorter one is ignored with a warning), a
  request with no session cookie and `Authorization: Bearer <token>` is served
  as a session for `GET` and `HEAD` only; any other method gets `403`, a wrong
  token `401`. It is compared in constant time, held as a secret (never logged
  nor returned), and has no Plex account, so choosing the server needs a real
  sign-in. For scripts and agents that read the API (diagnosis, monitoring).
- Plex tokens (account and server) are stored in SQLite, never logged and never
  returned by the API.

### First run

1. The page shows **Sign in with Plex** (setup mode, above).
2. Once signed in, the user picks one of the servers the account owns; the
   account becomes the admin.
3. The home page then says "No library scanned yet" with **Scan all**
   (§9); nothing is scanned before that click.
4. Without a TMDB token (Settings, below) the scan still reads Plex, skips
   linking and says why; fanart.tv, OpenRouter and OpenSubtitles.com are
   optional and only add features once their key is set.

### TMDB
- The user supplies a **TMDB API Read Access Token (v4 bearer)** in settings
  (or `TMDB_TOKEN` env var).
- Respect TMDB rate limits (client-side throttle + retry with backoff on 429).

### fanart.tv (optional)
- A **project API key** in settings (or `METADATARR_FANART_API_KEY`), plus an
  optional **personal key** (`METADATARR_FANART_CLIENT_KEY`). fanart.tv
  documents that new images reach a project key after about 7 days and a
  personal key after about 2. Without a key, fanart.tv is skipped and nothing
  is reported.
- Both keys are secrets: write-only through the API, sent only in the
  `api-key` / `client-key` request headers (never in a URL), never logged.
- `POST /api/fanart/test` checks a key (the one in the body, or the saved one).

### OpenRouter (optional, AI assist)
- An **OpenRouter API key** in settings (or `METADATARR_OPENROUTER_API_KEY`).
  Without a key, AI assist is hidden. The API root is a setting too
  (`METADATARR_OPENROUTER_BASE_URL`, default `https://openrouter.ai/api/v1`),
  so any OpenAI-compatible gateway works.
- The key is a secret: write-only through the API, sent only in the
  `Authorization: Bearer` header, never logged.
- `POST /api/ai/test` checks a key (the one in the body, or the saved one)
  with OpenRouter's `GET /key`; a gateway without that route is checked with
  its model list.
- The AI section of Settings links to the **translation lab** (#42, see
  "Translation lab" in §8): subtitle translation models tried on a sample
  before they are picked here.

## 5. Libraries & depth

| Plex type | TMDB entity | Depth |
|---|---|---|
| Movie | `movie` | item |
| TV Show | `tv` | show + seasons + episodes (#7) |
| Collection | `collection` | item |

## 6. TMDB linking

Linking runs as the second phase of every scan ("Linking with TMDB…"). If no
token is configured, it is skipped and the scan explains why.

1. **Movies, shows and collections:**
   1. a `tmdb://` GUID on the Plex item → `linked` (source `guid`);
   2. otherwise an `imdb://` or `tvdb://` GUID resolved through TMDB `/find`
      → `linked` (source `find`; not available for collections);
   3. otherwise a **search** by title + year, then by original title, then
      without the year. Up to 5 results are kept as candidates → `suggested`.
      With no result at all → `unmatched`.
2. **Seasons** inherit their show's link (`/tv/{id}/season/{n}`). They are
   `unmatched` if the show isn't linked or TMDB doesn't have that season.
   **Episodes** (#7) inherit their season's link (kind `episode`, source
   `parent`, by episode number): `unmatched` if the season isn't linked or
   TMDB's season has no episode with that number. Linking them makes no
   request: the season's fetch lists its episodes and is cached with it
   (`tmdb_entities.episodes`: number, air date, still, title and overview per
   language). The episodes are read in English (TMDB's default) and, one more
   request per language, in the target language of every TV library and the
   show's original language. TMDB answers a missing translation with a
   placeholder title ("Episode 5", "Épisode 5") and no overview: those are not
   stored. A target language added later reaches a cached season when it
   expires (7 days).
3. **Manual matches:** the user can confirm a candidate or search TMDB and
   pick any result. Manual links (source `manual`) are never replaced by
   automatic linking. "Reset to automatic" removes the manual link.
4. A `tmdb://` ID that no longer exists on TMDB → `unmatched`.
5. Items scanned before any linking ran show as `pending` ("not linked yet").

Every item shows its link status and, when linked, a link to its TMDB page.

**Cached TMDB data** (SQLite, refreshed after 7 days): title, original title
and original language, year, **every image** (poster, backdrop, logo, each
with its `iso_639_1` language, size and vote average) and the
**translations** (title, overview, tagline per language).

**Client:** TMDB API v3 with the v4 bearer token. Requests are throttled to
20 per second, and HTTP 429 and 5xx responses are retried with exponential
backoff (honouring `Retry-After`, 5 attempts).

## 6b. fanart.tv lookup

The third phase of a scan ("Looking up logos and square art on fanart.tv…"), after TMDB
linking. Only **movies, shows and collections without a Plex `clearLogo` or
`backgroundSquare`** are looked up:

- **Movies** by their TMDB ID (the TMDB link, else a `tmdb://` GUID), else an
  `imdb://` GUID.
- **Shows** by their TVDB ID: a `tvdb://` GUID, else the TVDB ID TMDB has for
  the linked show (`/3/tv/{id}/external_ids`, remembered per item).
- **Collections** linked to TMDB, by their TMDB collection ID on fanart.tv's
  movie endpoint (e.g. `/v3/movies/263`, The Dark Knight Collection). A TMDB
  collection ID can also be a TMDB movie ID, so the entry is accepted only if
  it has **no IMDb ID** (collections never have one, movies almost always do);
  otherwise it counts as "not found" (#55). Unlinked collections are skipped.

Kept: the logos (`hdmovielogo`/`movielogo`, `hdtvlogo`/`clearlogo`) and the
square art (`moviesquare`, `tvsquare`), with their language (`00` = no text),
likes and size (HD logos 800×310, SD 400×155, square art 1000×1000).
Entities cached before square art was kept are fetched again at the next scan.
Responses, including "not found", are cached in SQLite for 7 days. Requests
are throttled to 10 per second and 429/5xx are retried with backoff.

The phase never fails a scan: a rejected key or an outage is reported in the
scan message ("fanart.tv skipped: …"), and the TMDB data stays.

## 7. Audited metadata

For each item (and season, for shows):

- **Artwork:** poster (`thumb`), background (`art`), **logo** (`clearLogo`),
  **square art** (`backgroundSquare`, see below), theme music (shows).
- **Square art** (#10): the 1:1 background that the Plex mobile apps (iOS,
  Android) show instead of the 16:9 background, which TV apps and Plex Web
  keep using. Plex Media Server **1.43.0** added it: an `Image` entry of type
  `backgroundSquare` in `/library/metadata/{id}` (no top-level attribute like
  `thumb`/`art`), uploaded at `/library/metadata/{id}/squareArts`, for movies,
  shows and collections. Older servers never return it. **TMDB has no square image type**
  (posters, backdrops, logos, stills). **fanart.tv has one**: `moviesquare`
  and `tvsquare`, 1000×1000 JPEG with a language, not available for every
  title. They are listed on the item detail (see §6b and §8).
- **Logos Plex offers** (#51): `GET /library/metadata/{id}/clearLogos` (like
  `/posters`, `/arts`, `/squareArts`) lists the logos Plex can use for an item:
  the ones its metadata agents found, uploaded ones and local assets. The
  answer is a `MediaContainer` of `Metadata` entries (in XML, `Photo`
  elements) with only these attributes:

  | Attribute | Meaning |
  |---|---|
  | `key` | where Plex serves the image: a server path (`/library/metadata/{id}/file?url=…`) or the provider's absolute URL |
  | `ratingKey` | the option's identifier (`metadata://clearLogos/…`, `upload://…`, or the URL itself); selecting takes it |
  | `thumb` | a smaller copy (path or URL) |
  | `provider` | `local` for a local asset; may be empty for uploaded and agent images |
  | `selected` | the image the item uses now |

  There is **no language and no size**. Selecting an option is
  `PUT /library/metadata/{id}/clearLogo?url=<ratingKey>` (singular endpoint),
  as python-plexapi's `setLogo` / `Logo.select()` does (4.18.3:
  `BaseResource` in `media.py`, `LogoMixin` in `mixins/resources.py`). When
  the list is not empty for an item without a logo (e.g. a logo removed with
  `DELETE …/clearLogo`, or an agent that found logos without selecting one),
  the item can be fixed with nothing but the Plex token. This shape comes from python-plexapi and was
  **not checked on a real server** for this change: check it there and update
  this section if a server answers differently.
- **Text fields:** title, original title, sort title, summary, tagline,
  year/originally available, content rating, studio, genres, ...
- **Languages:**
  - *Metadata language:* is the title/summary in the target language? Detected by
    comparing with TMDB's translations (see `title_in_target_lang` and
    `summary_in_target_lang` below).
  - *Audio tracks* and *subtitles:* languages present in the media streams
    (movies and episodes).
  - *Artwork language:* **Plex does not expose which language its poster or
    logo is in**, only whether one exists, neither for the current image nor
    for the ones it offers (`/clearLogos`, below). So no Plex-side check is possible.
    TMDB's artwork languages (`iso_639_1`) are cached and used by the
    missing-logo view (#7): "TMDB has a logo in your language".
- **Subtitles through the Plex API** (#105), verified on PMS 1.43.5 (full
  notes and probe: [`docs/research/plex-subtitles.md`](research/plex-subtitles.md)):

  | Need | Route | Result |
  |---|---|---|
  | Read a sidecar/downloaded/uploaded track | `GET /library/streams/{id}.srt?format=srt&encoding=utf-8` | ✅ SRT (Plex converts ASS/VTT and the encoding; sent as `text/html`) |
  | Read an embedded track | same route; subtitle-only transcoder | ❌ `501`; ❌ `400` |
  | Read an embedded text track (#110) | the Part key with `Range`, demuxed in pure Go | ✅ MP4 `tx3g` (sample tables), Matroska SRT/ASS/WebVTT (blocks listed in `Cues`), and the timing of Matroska PGS (#67: the first 64 bytes of each listed block); otherwise the whole file with `download=1`, in the background |
  | Upload | `POST /library/metadata/{key}/subtitles?title=<name>.<lang>.srt&format=srt`, file as body | ✅ language guessed from `.<lang>.` in the title; adding `language`, `forced`, … gives `500`. Plex **selects** the new stream |
  | Selection | `PUT /library/parts/{id}?subtitleStreamID={id}&allParts=1` (0 = none) | ✅ |
  | Delete | `DELETE /library/streams/{id}` | `403` unless "Allow media deletion" is on |
  | File bytes (release hash) | the Part key with `Range` | ✅ `206` |
  | Plex's own subtitle search | `GET /library/metadata/{key}/subtitles?language=&hearingImpaired=0&forced=0` | ✅ candidates with `score`, no `perfectMatch` |
  | Plex downloads a search result | `PUT /library/metadata/{key}/subtitles?key=<result key>` | asynchronous: the stream appears on a later read; Plex selects it |

  A stream with a `key` is external; without one it is embedded, found in
  the file by its `index` (ffprobe order: Matroska `TrackEntry`, MP4 `trak`).
  Embedded text tracks of MKV/WebM/MP4/M4V/MOV parts are read out of the file
  and cached per part key (it holds the changestamp) and track
  (`embedded_subtitles`), so a file is read once. **PGS in Matroska** (#67)
  is read for its **timing only** (no OCR): each display set's composition
  (PCS) shows objects or clears the screen, so a caption lasts from its show
  to the next show or clear of its track (10 s at most), with the text
  `[image subtitle]`. Alignment and scores only use timing, so it is a
  reference; AI translation and the match check need text and refuse it
  (`409`). VobSub, and image tracks outside Matroska, are never usable.
  **Its text read by AI** (#104, on a click only, never in a scan): each
  display set is read whole and decoded in Go (palette PDS, run-length
  objects ODS placed by the PCS) into a grayscale PNG, dark text on white;
  the pictures go to the image subtitle model (`ai_model_image_text` /
  `METADATARR_AI_MODEL_IMAGE_TEXT`, default `google/gemini-3.1-flash-lite`,
  `off` disables it; only models taking images are listed), 20 per request,
  4 requests at a time, answering each one's text and whether it is sure of
  every word (an invalid answer is retried once). The lines and pictures are
  kept per part key and track (`subtitle_image_text`,
  `subtitle_image_pictures`); from then on the track is a **text** reference
  (`ai_text`, no longer `timing_only`): picked like a text track, translated
  and used by the match check. Nothing is written to Plex.
  **Its caption pictures shown** (#170, storyboard 12a–12c, free, no AI):
  `GET /api/items/{key}/subtitles/pgs/{stream}/caption?at=` answers the
  caption showing at that time (ms) as the film draws it (the palette's own
  colours on a transparent PNG). Only the display sets indexed near it are
  read (30 s before, 30 s ahead, so a clip's next lines come with it); the
  track's index and pictures stay in memory (8 tracks), never in the
  database. A file whose Cues don't index the track answers `422` with the
  reason; no caption then, `404`. The subtitle tab's Reference column shows
  the picture in place of `[image subtitle]` (a row's picture is asked for
  once it is on screen), and the clip dialog draws it on top, sized as on a
  1920-wide frame, in place of the reference line; while it loads it says
  "Cutting the English captions out of the file…", and an unindexed file
  keeps `[image subtitle]` with the reason under the video. A PGS track whose
  text was read by AI keeps its text in the column; the dialog still shows
  the picture.
- **Target language:** the primary subtag of the Plex library's language
  (`fr-FR` → `fr`), overridable per library. Plex ISO 639-2 stream codes
  (`fra`, `fre`) and BCP 47 tags (`fr`, `pt-BR`) are normalised to ISO 639-1.

## 8. Checks & scoring

Each check returns **pass**, **fail** or **n/a** (wrong item type, or not
enough data to decide). n/a checks don't count.

| Check | Applies to | Default | Rule |
|---|---|---|---|
| `tmdb_linked` | all, episodes included | on, 3 | linked to TMDB (auto or manual; episodes through their season) |
| `has_poster` | all | on, 3 | `coverPoster` image or a `thumb` |
| `has_background` | movie, show, collection | on, 2 | `background` image or `art` |
| `has_logo` | movie, show, collection | on, 2 | `clearLogo` image |
| `has_square_art` | movie, show, collection | off, 1 | `backgroundSquare` image (PMS ≥ 1.43.0) |
| `poster_resolution` | all | on, 1, warning | poster ≥ 1000×1500 (see below) |
| `background_resolution` | movie, show, collection | on, 1, warning | background ≥ 1920×1080 |
| `logo_resolution` | movie, show, collection | on, 1, warning | logo ≥ 800 px wide |
| `has_summary` | movie, show, collection, episode | on, 2 | non-empty summary |
| `has_thumb` | episode | on, 1 | a `thumb` (the episode's still) |
| `generic_title` | episode | on, 2 | fails when the title is a placeholder (`Episode 5`, `Épisode 5`, `Ep. 5`, `S01E05`, a bare number) while TMDB has a real title in the target language; n/a without one |
| `has_tagline` | movie | on, 1 | non-empty tagline |
| `title_in_target_lang` | movie, show, collection, episode | on, 2 | see below |
| `summary_in_target_lang` | movie, show, collection, episode | on, 2 | see below |
| `audio_target_lang` | movie, episode | on, 2 | an audio track in the target language |
| `audio_original_lang` | movie | off, 1 | an audio track in TMDB's original language |
| `subtitle_target_lang` | movie, episode | off, 1 | a subtitle track in the target language, or an audio track in it (an item with neither fails, #82) |

"All" means movie, show, season and collection; checks on artwork other than
the thumbnail do not apply to episodes. An episode's text checks compare with
the TMDB episode's title and overview (cached with the season, §6).

**Missing episodes** (#7): for each linked season, the episodes TMDB has and
Plex doesn't, by episode number. Specials (season 0) and episodes not aired
yet (or without an air date) are left out. A season's detail page lists them
(number, title in the target language, else English, air date); a show's
detail page shows the count, in total and per season. A season TMDB has but
Plex doesn't is not counted.

**Text in the target language:** the check fails only when (a) TMDB has the
text in the target language, (b) the Plex text differs from it, and (c) the
Plex text equals TMDB's text in **another** language. Comparisons ignore case,
punctuation and spacing. A custom title or summary passes, and without TMDB
data in the target language the check is n/a. TMDB often omits a translated
title that would be identical to the original, which is why (a) is required.

**Image resolution** (#59): a small image looks pixelated on a big screen.
The scan measures each Plex poster, background and logo (see §9). A
resolution check fails when the image is smaller than its **minimum size**
(width × height, either side 0 = any; 0–10000) and is n/a when the item has
no such image or it could not be measured. The minimum is set per check (so
per image kind) in Settings, next to the weight
(`PUT /api/checks` `{"poster_resolution": {"min_size": {"width": 680, "height": 1000}}}`).
These checks have the **warning** severity: they count in the score like the
others, but the UI shows a failure as ⚠ rather than ✗.
- Library table: the ⚠ cell shows the Plex size, and "↑" when TMDB or
  fanart.tv has a sharper image (one that meets the minimum). The API returns
  it per item as `resolution` (`{"poster": {"width", "height", "min_width",
  "min_height", "low", "sharper"}}`), for failing kinds only.
- Item detail: each Plex image shows its size. A low-resolution one gets a
  "may look pixelated" note with a **suggested** image: the best-ranked
  candidate (target language, textless, others; for logos TMDB and fanart.tv
  together) that meets the minimum, and "Use the suggestion". Candidates
  under the minimum are marked "low-res".

- Each check can be **enabled/disabled and weighted (0–10)** in Settings.
- **Score** = Σ weights of passed checks ÷ Σ weights of applicable enabled
  checks, from 0 to 100 % with one decimal. It is empty if no enabled check applies.
- **When results are computed:** at the end of every scan, after a
  configuration change, after a target-language change, and after a manual
  TMDB match (the item, its seasons and episodes).
- Every list can be filtered by failing check(s), library, type (seasons
  included), link status and score bucket (`full` 100 %, `high` 80–99 %,
  `mid` 50–79 %, `low` < 50 %, `none`), and sorted by title, score or
  Plex added date in either direction (`sort=title|-title|score|-score|added|-added`;
  `added` is newest first; the library list defaults to it). Each item carries its
  per-check results (`results`: pass or fail; absent = n/a), and the library
  summary counts items per type, link status and score bucket.
- `has_square_art` is off by default: only the mobile apps use square art,
  and on a server older than 1.43.0 it would fail for every item.
- **Shared test cases** (#77): the rules above are pinned by
  `internal/checks/testdata/shared/checks.json`, run by the Go tests and by
  every other implementation of the checks (the iOS app). It holds the
  catalog's rule fields (types, default enabled, weight, severity, minimum
  size), at least one passing and one failing case per check, score cases
  (weights, n/a checks left out, no score, one decimal rounded half away from
  zero, the default rules) and the language, text and placeholder-title
  normalisation. A rule change updates the file in the same PR.

### Navigation

- The app looks like a desktop application (#257) and fills the window; the
  content scrolls, not the page. On a computer: a side menu that collapses
  (Overview, Library, Review with what waits, Jobs with what runs, Settings,
  then the libraries), a top bar with the page's title and actions, and a
  status bar (what is listed, last scan, running jobs, OpenRouter balance,
  spend this month). Under 768 px: the title on top and five bottom tabs.
- The menu and the status bar read `GET /api/status` (`running`, `review`,
  `spent_month`, `balance`, `scan`, `libraries`) on each page change and every
  15 s while the tab is visible. The balance is read from OpenRouter at most
  every 5 minutes. A question mark on Jobs means the count is unavailable.
- Review counts the subtitle drafts waiting, plus the metadata batch when it
  is ready to be written. Until they become one list, Library shows Subtitles
  and Missing logos as two tabs.
- Color is status only: green good, orange needs work, red missing or failed,
  blue running, violet waiting for review, grey neutral. Amber is for the main
  button, ticks and links. Both themes meet WCAG AA contrast; Settings holds
  the theme, else the system's is used. Keyboard users can skip to the content.
- Settings has links to Providers, Preferences and Administration. AI models
  expand on demand. Save feedback appears at the affected setting. Unrelated
  edits survive a save and failed requests leave the draft available for retry.
- If a status read fails, Libraries retains the last scan result and offers
  Refresh status. Automatic retries back off from two seconds to thirty.
  Neither retry path starts a new scan. Scan buttons stay disabled while
  status is unknown or a scan is in progress.

- Every page below the top level has one back button, named (tooltip, screen reader) after the page
  you came from in this tab (e.g. "← Movies", "← Subtitle studio") and going
  back with `history.back()`, so that page returns as it was (filters, page,
  scroll). The in-app history of the tab is kept in `sessionStorage`
  (`metadatarr.history`) so it survives a reload. Opened directly (new tab,
  bookmark), the button falls back to the parent page: library → Libraries,
  item → its season/show or its library, item studio → Subtitle studio,
  job → Jobs, Find subtitles run → Subtitle studio, review queue → Subtitle studio, lab run → Translation lab,
  batch-action review → Libraries.
- Each page sets its title (`… · Metadatarr`), which names it in that button:
  an episode is `Show S01E02`, a season `Show · Season 1`.
- Lists keep their state in the URL and remember it for the next visit
  (`localStorage` `metadatarr.list.{name}`): the subtitle studio
  `?library=&tab=&q=&sort=&audio=&foreign=&shown=`, missing logos
  `?library=&type=&bucket=&q=&offset=`, jobs `?state=`. Default values are
  left out of the URL. Coming back restores the scroll position once the rows
  are loaded.

### Batch actions (#59)

Lists are where the work happens: select rows, pick one action, review, one
confirmation; it runs in the background.

- **Library table:** a checkbox per row (and one for the page) and, while rows
  are selected, a sticky action bar: *Confirm TMDB match* (TMDB's best search
  result, for rows waiting for a match), *Best logo*, *Best poster*, *Best
  backdrop* (`checks.BestArtwork`: TMDB's best for the target language; for
  logos TMDB, fanart.tv and Plex's offers ranked together, as in the
  missing-logo view), *AI title / summary / tagline* (one AI draft per item,
  billed by OpenRouter: the bar asks first, in the page). A "Missing logo"
  quick filter (`failing=has_logo`) lists the items to select for *Best logo*.
- **Subtitle studio:** selecting rows shows the same sticky bar: *Re-check*
  (`POST /api/subtitles/recheck` `{"keys": [...]}`: the rows are measured
  again in the background, one at a time, only reading from Plex and never a
  whole file; `GET /api/subtitles` lists them in `measuring` until done, and
  the overview refreshes every 3 s meanwhile), *Find subtitles (N)…*,
  *Translate with AI…* (#46) and *Delete external subtitles…*. Drafts are not
  applied from a list: *Review N drafts* (selected rows *Ready to apply*) and
  "Review the drafts" on that tab open the review queue (#136).
- **Review page** (`/bulk`): `POST /api/bulk` `{"action":
  "match|logo|poster|background|ai_text", "field": "summary|tagline|title"
  (ai_text), "keys": [...]}` (1 to 1000) prepares each row in the background,
  one at a time: what will change (before → after, as text or images) or why
  there is nothing to do. `GET /api/bulk` (polled while preparing or applying)
  returns the job; AI text shows what the drafts cost. Rows are checked
  (subtitle drafts are not a batch action since #136: the review queue
  applies them). "Write N changes to
  Plex" asks once, in the page, then `POST /api/bulk/apply` `{"id", "keys"}`
  applies the checked rows in the background (see "Editing in Plex"); each
  row ends *applied* or *failed* with the route's error. `DELETE /api/bulk`
  stops a preparation or clears the job (not while applying). One job at a
  time; starting another replaces a job not being applied. The Jobs page
  lists it as a job. The job is kept in SQLite (`bulk_jobs`, `bulk_items`,
  #233), each row written down as it is prepared and as it is applied, so a
  restart finds it as it was: a preparation carries on with the rows not
  prepared yet, and an apply the user confirmed carries on with the checked
  rows not written yet (a row cut off mid-write is replayed: its route sets a
  value). The replayed routes run in-process under the batch action's own
  session, not the clicking browser's cookie, so a resume needs no browser.

### Missing-logo view (first use case)
The **Missing logos** page (also linked from the home page) lists every movie,
show and collection that has no Plex `clearLogo`. Seasons are excluded. Each
item falls in exactly one bucket:

| Bucket | Meaning |
|---|---|
| **In your language** | TMDB or fanart.tv has a logo in the library's target language, or a logo without text, which fits any language |
| **Other languages only** | logos exist, none of them known to be usable in the target language (a Plex logo, language unknown, counts here) |
| **No logo anywhere** | linked to TMDB, and neither TMDB, fanart.tv nor Plex has a logo (API value `none_on_tmdb`) |
| **Not linked** | no logo found, and not linked to TMDB (or no TMDB data yet): match it first |

An item not linked to TMDB can still be fixable: fanart.tv finds shows by
their TVDB ID, and Plex offers its agents' logos. "Fixable" = the first two
buckets, and it is the default tab.

- Filters: library (with missing/fixable counts per library), type, title.
  Bucket tabs show counts for the current filters.
- Each item shows its **Plex poster** (through a session-protected proxy,
  `GET /api/items/{key}/poster`, so the Plex token never reaches the browser;
  only stored poster paths can be fetched) and links to TMDB and fanart.tv.
- **Logo candidates** from every provider (up to 12; a link to the item detail
  for the rest): the target language first, then textless logos, then Plex
  logos (language unknown), then other languages. Within a language, TMDB
  logos come before fanart.tv ones (TMDB votes and fanart.tv likes are not
  comparable), then by votes or likes, then width. Each shows its language
  ("language unknown" for Plex), a source badge (TMDB, fanart.tv, Plex), its
  size ("size unknown" for Plex) and its vote (★) or likes (♥); clicking it opens the
  preview dialog below. The preview background can be switched between dark and
  light (many logos are white) and the choice is remembered in the browser.
- Clicking a candidate opens a preview dialog (large logo on the chosen
  background, language, size, full-size link) with **Apply to Plex**; the item
  then leaves the list. Logos can also be applied from the item detail, or to
  many items at once with *Best logo* (Batch actions, above).

### Library overview and item detail
- **Dashboard (home):** for each library, its average health, item counts, last
  scan, "Scan", and its 3 most frequently failing checks. Each check links to
  the library filtered on it (`/libraries/{key}?failing=<check>`). It also has
  a missing-logo summary card.
- **Library page** (#38): a metadata completion matrix.
  - **Tabs per item type:** Films | Collections (movie libraries), Shows |
    Seasons | Episodes | Collections (TV libraries), each with its count.
    Episodes are listed by show, season and episode number, titled
    "Show · S01E05 · Title"; the title filter also matches the show.
  - **Table** (≥ 768 px): poster thumbnail, title (year), score, one column per
    enabled check that applies to the tab's type (✓ pass, ✗ fail, – n/a, told
    apart by icon and label, not only colour), and "Open in TMDB" (TMDB
    wordmark) or the link status when not linked, and "Open in Plex" (Plex Web
    on app.plex.tv, by the server's machine ID). The page uses the full window
    width so the columns fit; only the page scrolls vertically. Sticky header and title
    column. Clicking the Title or Score header sorts, again to reverse.
  - **Cards** (< 768 px): the same data, with pass/fail chips (n/a hidden).
  - **Filters:** link status, completion bucket (100 %, 80–99 %, 50–79 %,
    < 50 %, no score) with counts for the tab, failing check, title.
  - Clicking a row or card (or Enter/Space) opens the **item detail page**
    below (Ctrl/⌘ or middle click: in a new tab). Browser Back, or the item
    page's "← Back", returns to the list as it was, scroll position included.
  - Tab, filters, sort, search and page are kept in the URL
    (`?tab=&link=&score=&failing=&sort=&q=&offset=`). Old `?item=` links
    redirect to the item page.
  - The browser also remembers that list state and the scroll position per
    library (`localStorage`, `metadatarr.library.{key}`). Opening a library
    without URL params (or reloading it) restores them; a URL with params wins.
- **Item detail** (`/items/{key}`, deep-linkable), Plex vs TMDB side by side.
  A show lists its seasons (with missing-episode counts), a season its
  episodes and missing episodes (§8), an episode is titled "S01E05 · Title"
  and compared with the TMDB episode's text (title and summary only, no
  manual match):
  - **artwork:** poster, background, logo and square background (seasons:
    poster only; episodes: their thumbnail only, without TMDB candidates), as Plex has them (through the image proxy), with their size
    and the low-resolution warning and its "Use the suggestion". Nothing else:
    clicking an image opens the **artwork dialog** (#82):
    - the selected image large (Plex's by default), with its source,
      language, size and "Use in Plex"; below, **one tab per provider**: Plex
      (the current image and, for a missing logo, the logos Plex offers,
      marked "offered", with "Use in Plex"),
      TMDB (**every** image of that type, the best for the target language
      first), fanart.tv (the item's logos or square art, when it was looked up;
      the square background has no TMDB tab) and, for logos with AI on, ✨ AI
      (the AI logos, each with its size and what it cost, and the tools to make one). Each tab shows its count
      (shown/total when the language filter hides some) and one horizontal
      carousel, so the dialog does not scroll. It opens on the first provider
      with candidates. Hovering an image shows a magnifier on its
      corner. Clicking a thumbnail selects it and opens it full size, as does
      clicking the large image; the image opens full size (the original for TMDB
      and fanart.tv) over a dark see-through layer; a click or Esc closes it,
      ← / → (keys, or the on-screen ‹ › for touch) go to the previous / next
      image of the same provider (wrapping), selecting it.
      A logo keeps the backdrop chosen in the dialog (black, white,
      transparency, or over the background / square art). Thumbnails load only
      when they scroll into their carousel, so providers are not asked for
      images nobody sees;
    - a **language filter** (#79) narrows the TMDB and fanart.tv carousels. It
      is a setting per artwork kind (Settings → Artwork languages:
      `art_langs_poster`, `art_langs_background`, `art_langs_logo`,
      `art_langs_square`, env `METADATARR_ART_LANGS_{POSTER|BACKGROUND|LOGO|SQUARE}`):
      comma-separated language codes, `none` for images without text, empty
      for all (default), e.g. `none` for backgrounds and `fr,en` for logos. The
      dialog shows the active languages in one line with "show all" (for that
      dialog only) and a link to Settings. Each carousel says how many images
      the filter hides, and the "best" mark still means the best image overall;
    - **logos:** a backdrop toggle, black by default (white, transparency
      checkerboard), and "Over the background" / "Over the square art" to see
      the logo on the item's own background (Plex, else TMDB's first) or square
      art (Plex, else fanart.tv's first). The AI logo tools live here only:
      "✨ Upscale" / "✨ Make a {lang} version" on the selected logo, the rest
      in the ✨ AI tab;
  - **text:** title, original title, summary, tagline and year as Plex has
    them (empty ones marked). "Edit" opens a dialog with one input per field next to TMDB's text in the
    target language, each with "← Use TMDB";
  - **audio and subtitles** (movies and episodes): the target language and TMDB's original
    language are marked;
  - **every enabled check** with its result (✓ / ✗ / n/a) and weight;
  - **link:** status, a TMDB link, and the match panel to confirm or change it;
  - **seasons** of a show (each opens its own detail); a season links back to
    its show;
  - **details:** genres, studio, rating, release date, Plex IDs (linked to
    TMDB, IMDb and TVDB), last scan and TMDB data date.
- **Editing in Plex** (#11), after an in-page confirmation dialog (not `window.confirm()`, which browsers can silence, #75):
  - `PUT /api/items/{key}/artwork` `{"kind": "poster|background|logo", "file_path": "/x.jpg"}`:
    only a `file_path` among the item's cached TMDB images of that type is
    accepted. Plex downloads it from `image.tmdb.org/t/p/original`
    (`POST /library/metadata/{key}/posters|arts|clearLogos?url=`).
  - `PUT /api/items/{key}/artwork` `{"kind": "logo|square", "source": "fanart", "url": "https://assets.fanart.tv/..."}`:
    only a URL among the item's cached fanart.tv logos (or square art) is
    accepted; Plex downloads it from `assets.fanart.tv`
    (`POST /library/metadata/{key}/clearLogos|squareArts?url=`, then
    `clearLogo.locked=1` or `squareArt.locked=1`).
  - `PUT /api/items/{key}/artwork` `{"kind": "logo", "source": "plex", "id": "metadata://clearLogos/..."}`:
    only the `ratingKey` of a logo Plex listed for the item at the last scan
    (and not the selected one); Plex selects it
    (`PUT /library/metadata/{key}/clearLogo?url=<ratingKey>`, then `clearLogo.locked=1`).
  - `PUT /api/items/{key}/artwork` `{"kind": "logo", "source": "ai", "id": "..."}`:
    only one of the item's stored AI logos; it has no public URL, so the PNG
    is **uploaded** to Plex as the request body (`POST /library/metadata/{key}/clearLogos`).
  - `PATCH /api/items/{key}` `{"fields": {"title": "...", "year": "1999"}}`:
    `title`, `original_title`, `sort_title`, `summary`, `tagline`, `year`
    (`PUT /library/metadata/{key}?title.value=...`).
  - `POST /api/items/{key}/subtitles/drafts/{id}/save` (subtitle studio,
    below): uploads the draft as SRT
    (`POST /library/metadata/{key}/subtitles?title=<title>.<lang>[.forced][.sdh].srt&format=srt`),
    then restores the item's previous subtitle selection
    (`PUT /library/parts/{id}?subtitleStreamID=`) unless the user asked to
    select the new track. The new stream id is recorded on the draft (the studio
    then selects its chip).
  - `POST /api/items/{key}/subtitles/drafts` with `candidate=plex:<key>`
    (subtitle studio, "Try this one"): makes Plex download one of its own
    search results (`PUT /library/metadata/{key}/subtitles?key=`), waits up
    to 30 s for the new stream, then restores the previous subtitle
    selection. Plex marks such a download `transient`: with the server pref
    `SubtitlesPersistIfAdmin` off (the default) it only exists while it is
    selected, and any other selection deletes it (PMS 1.43.5, #71). So a
    transient download, once read, is uploaded as the item's own track (the
    save route's upload, named as there) before the selection is restored, and
    Plex drops its copy. The raw track's stream id (that upload, or the
    download on a server that persists it) is recorded on the draft
    (`raw_stream_id`); it stays in Plex until the user deletes it (below).
  - `DELETE /api/items/{key}/subtitles/streams/{id}` (subtitle studio, 🗑 on
    an external subtitle chip, after a confirmation, #37): deletes one of the
    item's **external** subtitle tracks (`DELETE /library/streams/{id}`);
    embedded and image tracks are part of the media file and are refused
    (`400`). The sync check is measured again afterwards. A subtitle Plex
    downloaded or that was uploaded is deleted; a sidecar `.srt` next to the
    media file may only be hidden by Plex and come back at the next scan
    (unverified; the confirmation says so).
  - **Batch actions** (#59, below): after the review page's in-page
    confirmation, the server replays the routes above (artwork, fields, TMDB
    link) once per checked row, in the background, with the
    session of the user who clicked. Preparing never writes to Plex.
  - Every written field is **locked** in Plex (`<field>.locked=1`), so a Plex
    metadata refresh keeps it. The item is then re-read from Plex, its checks
    recomputed, and the updated detail returned.
- **Image proxy** `GET /api/items/{key}/image/{poster|background|logo|square}?w=`:
  only stored Plex paths are served; logos are requested as PNG to keep their
  transparency, and the Plex token never reaches the browser. The scanner
  stores each Plex image type's URL (`image_urls`). Items scanned before this
  change get their logo URL at the next scan.
- **Plex logo proxy** `GET /api/items/{key}/plex-logos/image?id=<ratingKey>&w=`:
  one of the logos Plex offers for the item (only options stored by the last
  scan), through the photo transcoder as PNG (its `key`; `thumb` if it has no
  `key`). The item detail lists them as `plex_logos` (candidates with
  `source: "plex"`, `id`, `provider`, `lang_unknown: true`, width and height 0).

### Subtitle studio (#105)

The **Subtitles tab of the item page** (#157, storyboard 10b:
`/items/{key}?tab=subtitles&lang={lang}`, `&draft={id}` opens a draft): a
movie or an episode has one page, the one gateway, with the tabs *Overview*
(TMDB link, audio & subtitles, details), *Artwork & text*, *Subtitles ·
{language}* and *Checks*; a show or season keeps its single page. The former
studio route `/items/{key}/subtitles/{lang}` redirects to the tab; the list,
the review queue and the jobs link to it. A target-language subtitle is
**timed against a subtitle already in Plex** (the reference), checked line by
line, then uploaded on an explicit click. **Movies and episodes** (#21: an episode's breadcrumb leads back to its show and season, its file is named "Show S01E05.fr.srt"); sources: a
**user-uploaded file**, a track already in Plex, or a **search candidate**
from Plex's own search or OpenSubtitles.com (#108). External
(sidecar/downloaded) and embedded (#110) text tracks are the reference, or
the source of an **AI translation** (#20).

- **One list** (nav "Subtitles", `/subtitles`, #96, #157 storyboard 10a): every
  movie and episode in one list with **filters** ("Needs attention" by default:
  no subtitle, out of sync, not measured; then *No subtitle*, *Out of sync*,
  *Not measured*, *In progress*, *Waiting for review*, *In sync*, *No
  reference*, *Forced only*, *Ignored* (#195) and *All*, each with its count; a filter
  with nothing in it is hidden), a library, audio language and search filter,
  and a bar of the rows in sync. It replaces the former To do list and All
  tracks: `/subtitles/all` redirects to it, its tab becoming the filter. One
  row per show (its episodes in the filter) or movie, worst first, with its
  state badge and **Open item →** (a show: **Open show →**); a ready row's
  badge opens the review queue, a running one its job; "N waiting for review ·
  Review" leads to the review queue. A show's row opens in place on its
  episodes (#115: code, title, state; each opens the item). An item Plex holds more than once (#117:
  two Media, e.g. 2160p and 1080p; the scan records each file's resolution and
  subtitle languages in `items.versions`, returned as `versions` when there are
  two or more) shows a small "2 versions · 2160p" badge, each file's external
  tracks on hover ("French ×2"). Ticked rows (Shift-click for a range)
  share a bar where each button starts one job: "Find subtitles…", "✦ Translate
  with AI…", "Re-check" and "Delete external subtitles…" (below); the plan
  leaves out the rows it can't act on. **Find subtitles** is the one name of the
  batch (#136, storyboard 04: no more "Auto download", "batch fix" or "Download
  with AI checks"); it starts from this bar or the item studio's
  header, all opening the same plan. **The plan** sheet (#115,
  storyboard 03b, 04b) lists its steps (Plex's subtitle search, then OpenSubtitles.com
  when Plex has nothing; files named for another episode skipped; the best one
  re-timed; ✦ the AI check) and says that a file scoring 85 or more goes to Plex
  on its own (batch `source` `plex`, `mode` `ai_checks`, the radio button
  "Write good matches to Plex", the default), or, with "Send every file to
  Review" or AI not set up, that every file waits in Review
  (`mode` `manual`); its Start is the confirmation for the files written without
  a review. The Translate plan is estimated first (batch-mode jobs).
  **Delete external subtitles…** (#115) counts first (`POST
  /api/subtitles/delete-external` `{"keys", "lang", "dry_run": true}`, read-only),
  offers the library language only or every language with their track counts,
  and deletes after its red button: each external track of the items
  (`DELETE /library/streams/{id}`, a 404 counts as gone; never an embedded
  track), then the item is refreshed, its checks recomputed and its sync
  measured again. The answer counts `tracks`, `items`, `deleted` and lists the
  items Plex refused (`failed`, e.g. "Allow media deletion" off). "Review" opens the **review queue** (#98, `/subtitles/review`; since #136 the only
  place a draft from Find subtitles or an AI translation is checked and applied,
  "Review · 1 of N": the ready drafts, downloads first). A download shows its
  file, sync score and fit, its AI check (the batch's verdict and AI checks
  score, or "Check with AI", the match check), the drift graph, and its lines
  as *Doubtful* (issues, AI mismatches, reference lines nothing lines up with)
  or *Whole file* (reference and download side by side). Since #155 the lines
  come in **rows**: a downloaded line joins its best-matching reference line and
  every other one it covers for at least half its length, a reference line
  still alone joins the line overlapping it most, so a split or merged line is
  one row ("2 English lines in 1 French line") and "no line here" only shows
  for a reference line nothing overlaps (`rows` in the draft view). The
  **AI fix of the doubtful lines** (#155, storyboard 08a–08c): a card "✦ Check
  and fix the N doubtful lines" with its estimate (`GET …/drafts/{id}/fix`:
  rows, requests, subtitle model, cost; not offered on AI translations, without
  a text reference, under the sync threshold or over 300 doubtful rows) sends
  only the doubtful rows and 2 rows around each, at most 40 doubtful rows a
  request, to the subtitle model (`POST …/drafts/{id}/fix`). For each it answers
  ok, retime (the reference lines it translates), rewrite (new text), add (a
  line for a reference line with none) or wrong (its reason). Timings are
  computed, never invented: re-timed lines take the span of their reference
  lines, shared by length, between their neighbours; a move over 3 s is
  refused. The changes go to the draft with their before/after (`ai_fixes`,
  cost, model; migration 0034); each has Undo and "Undo all AI fixes"
  (`POST …/drafts/{id}/fix/undo`, `{"id": n}`, 0 = all; 409 once the lines
  were edited). Tabs *Still doubtful*, *Fixed by AI*, *OK as is*, *Whole
  file*. Find subtitles runs it on each kept file when its plan's "✦ Check and
  fix doubtful lines with AI" is on (`ai_fix`, default on with AI set up),
  after the AI check; the AI checks score is counted on the fixed file. Validate · write to
  Plex (the save route, selected) when the sync is at the threshold, else "Fix
  the timing in the studio" and "Validate anyway"; Reject deletes the draft
  (nothing was written). An AI translation shows its lines, the flags still
  open, the lines the review fixed ("was: …"), the cost and models
  (`GET /api/items/{key}/subtitles/drafts/{id}/ai`: the job's flags and
  corrections mapped onto the draft's lines, lyrics left out, its bible), tabs
  *Flagged and fixed*, *Fixed by the review* and *Whole file* with each line
  editable, the bible, and Validate · write to Plex or Reject.
- **Row states** (the list's filters; formerly the All tracks table, `/subtitles/all`): every movie and
  episode (#21: grouped by show and season, episodes always by number; the
  sort orders the movies, the search also matches the show; a season row
  shows "N of M episodes", "Show all M" adds the episodes the tab or search
  hides, and ▾ collapses the season), with its subtitle status in the library's language:
  *No subtitle* (the scan saw no subtitle in that language; only a warning,
  left out of "Needs attention", when an audio track is in that language; a
  check there records whether a new subtitle has a reference to be timed
  against, and the row says when it has none), *Not measured yet*,
  *Out of sync* (sync quality below `subtitle_sync_threshold`), *In sync*,
  *No reference* (no readable text subtitle in another language: the
  external subtitle can't be measured, or, for a row with no subtitle,
  `missing_no_ref`, shown "No subtitle, no reference", a new one can't be
  timed, checked or translated; add one in Plex), *Validated* (#73: no
  reference, but the checked track was validated, automatically by Plex sync
  and the character names, or by hand, see "Plex sync"; shown in the *In sync*
  tab, out of *No reference*). *No subtitle* keeps only
  the rows with a reference, which Find subtitles and AI translation
  can fix; those two bar actions leave the others out, *Forced only* or *Measure failed*, plus two tabs for
  the work in flight (#57): *In progress* (an AI translation is running, shown
  as its step and requests done, e.g. "AI translate 3/10", or Find subtitles
  still has to search it; the badge opens the job) and *Ready to apply* (a
  draft from an AI translation or Find subtitles not uploaded yet, with its
  sync score; the row opens that draft in the studio). The server computes
  each row's `state` and `work` (`GET /api/subtitles`): a running job wins
  over a ready draft, which wins over a batch skip (whose reason is shown
  under the badge). Only the newest AI translation of a row counts, and a
  draft made before the item's last applied subtitle is superseded (not
  ready any more); the row also says when Metadatarr last applied a subtitle
  (`applied_at`). While rows are in progress or being measured, the overview
  refreshes every 15 s. The selected tab's meaning is written under the tabs. Each row lists the movie's **audio** languages and the
  languages of its full (not forced) **embedded** and **external** subtitle
  tracks, which the scan records (#131), shown as flags (the language's main
  country; the code when there is none, the name on hover): the scored track is highlighted, the
  reference it is compared with outlined, at most four per list (library
  language and reference first, "+N" for the rest); the row names the
  reference with its **format** as a tag (`SRT`, `ASS`, `PGS`, …; PGS
  highlighted: timing only, #67), for a measured subtitle and for a missing
  one with a reference (`reference_codec` on the check). Sync quality is
  always measured for the library language. "Needs attention" (missing with a reference,
  out of sync, unchecked, failed; not *No reference*, which waits for a text
  subtitle to be added in Plex) is the default tab; "worst first" sorts missing, then by
  score. An **embedded** library-language subtitle (text or image) is muxed
  with the video, so it counts as **100 %** with no read (#131). Otherwise the
  external track is scored; forced tracks are skipped (they cover little
  speech by design) and the selected track is preferred.
  Sync is **measured in the background** (#57), one item at a time, for the
  rows never measured (and the *No subtitle* rows not yet known to have a
  reference), each once per scan of the item; it looks again every 2 minutes
  when idle (`Deps.SyncMeasureIdle`). It only reads, and never reads a whole
  file: an embedded reference the file's index doesn't list stays *Not
  measured yet* until a "Re-check" click on the row (which may read the whole
  file, §7). Each measure reads the subtitle and its reference from Plex
  and stores the score as is, the score after auto-alignment and the fit
  (`subtitle_sync`, one row per item). Saving a subtitle from the studio
  measures the item's sync again (#131: the selected external track, else the
  newest, i.e. the one just saved; the check is dropped if Plex can't serve it yet); a check that found no subtitle is ignored once a
  scan sees one. A click on a row opens the studio (#130), whose back button
  then returns to the overview (see Navigation). A *No subtitle* row offers "Find a subtitle"
  (opens the studio) instead of "Re-check" (#37). The overview is as wide as
  the library page; each row shows the poster (an episode its **show's**
  poster); below `md` the rows are cards (poster, title, sync badge and its
  explanation, the flags on one line, a
  full-width action; the score after auto-alignment is not shown, #115) and the tabs a `<select>`.
- **Reference:** the item's text tracks, external ones read live from Plex,
  embedded ones out of the file (§7, cached), and Matroska PGS tracks for
  their timing (#67), only when no text track is readable. The picker and a
  tag next to it show each track's format; with a PGS reference AI
  translation is hidden and the match check too (no text). The default follows
  `subtitle_reference_langs` (default `en`): earlier languages first, full
  before forced, then SDH, external before embedded; tracks in the target
  language are skipped. The user can switch and re-align. Image tracks are
  dimmed flags whose hover gives the reason they can't be used (PGS: "timing only"). **Without a
  readable reference** (#37) only "Upload your own file" and "Find a
  subtitle" are offered, with one line saying why (no AI translation, no
  re-timing): a draft is then kept **as is** (no alignment) and judged on the
  **film's length** instead of a sync score (`subtitles.CheckLength`, the
  Plex duration stored on the draft as `film_ms`): its last line must end no
  more than a minute after the film and not before 70 % of it (end credits).
  A draft failing it is poor and saving needs the override. Candidates rank
  on hash and file name only. A Matroska file whose `Cues`
  don't list its subtitle blocks is read whole, once, in the background, one
  file at a time: the studio and the sync check answer `409` with the
  progress until it is done, and the track list shows it.
- **Import a season's subtitle files** (#253, `specs/253-import-subtitle-files/`, storyboard
  page 20): "Import subtitle files…" on a show page, a season page and each season line of
  an opened show on `/subtitles` takes several files, a folder or one `.zip` chosen in the
  browser (`.srt`/`.ass`/`.ssa`/`.vtt`, 2 MB each, 200 files and 30 MB at most) and keeps
  them as a preview (`subtitle_imports`, 24 h). `POST /api/items/{key}/subtitles/import`
  matches each file to an episode (`internal/subtitles/importmatch.go`: `S01E02`, `1x02`,
  `Episode 2`, `E02`, `#02`, `第2話`, then the bare number that changes from file to file;
  absolute numbering when the numbers pass the season; the files' order when the counts are
  equal), detects the language (name tag, then a stop-word detector) and checks the length
  against the episode and the sync against another text track (a fixed offset is applied).
  `PUT /api/subtitle-imports/{id}` changes numbering, language and rows (episode, action,
  language); a conflict blocks the upload. An episode with a track in that language is
  skipped by default; "Add alongside" makes the imported track its preferred reference
  (`subtitle_reference_prefs`, read before `pickReference`), "Replace" deletes the old
  external track. `POST …/upload` (the dialog's button is the confirmation) uploads each
  ready file as the episode's own track through `uploadDraft` as a job of the Jobs page
  ("Import subtitles"); the done screen opens the ✦ Translate plan. The preview is
  read-only for Plex; free checks only (no audio timing check, no "Check on video" in the
  preview yet).
- **Subtitles from the audio** (#239, `specs/239-subtitles-from-audio/`, storyboard
  page 19): "✦ From the audio…" in the Subtitles tab of a movie or an episode (never a
  batch) makes the subtitle from what is said, in the library's language and, when it
  differs, in the audio's. It is a source of the AI translation job with two more steps:
  **Listen** (Plex's transcoder gives the audio as HLS, the track chosen with
  `audioStreamID` so the item's own selection is untouched; Metadatarr demuxes the
  MPEG-TS in Go, sends 5-minute pieces with a one-segment overlap to a speech-to-text
  model on OpenRouter, `POST /api/v1/audio/transcriptions`, default
  `openai/whisper-large-v3`, word timestamps; nothing is kept at the provider) and
  **✦ Correct** (names pass from the title, overview, TMDB cast and the season bible;
  a reasoning pass only on doubtful lines, or on every line with the preset's scope
  "all"; lines the speech made up are dropped). Speech checks flag a line that has a
  high no-speech probability, a low log-probability, a high compression ratio,
  repeated or filler text or more than 20 characters a second. Then Translate (skipped
  when the audio is already in the target language), the AI checks and the write.
  The **score** is the same formula and the same minimum (`subtitle_ai_checks_min`):
  the timing share is the percentage of lines no check doubted and Correct left
  alone, the AI part reads the subtitle against the transcript. Each subtitle at or
  above the minimum is written to Plex without review (the plan's Start, which says
  so, is the confirmation; "Send every one to Review instead" turns that off) and
  is marked "Made from the audio by AI"; the others wait in Review, which shows
  heard / after Correct / translated and the dropped lines. Presets carry a
  `listen` model and a `correct` step (model, reasoning, scope); "Best quality" uses
  `elevenlabs/scribe-v2` and corrects every line. Routes: `GET .../translate?source=audio`
  (the estimate: tracks, minutes, per-step cost), `POST .../translate` with
  `source: "audio"`, `GET /api/ai/listen-models`. No migration: the job's audio input
  lives in its JSON.
- **AI translation** (#20, #40: "✨ Translate with AI", shown when an
  OpenRouter key is set) runs as a **job** (see "Jobs" below), in steps, the
  way a human translator works. The model only sees cue texts by number;
  timing is never sent, and the draft keeps the reference's cues with the
  translated texts.
  - **Estimate** (`GET /api/items/{key}/subtitles/translate?lang=&reference=`,
    no model call): the lines, those sent (with a letter: a cue of `...` or
    `♪` alone is kept as it is), and per step the model, reasoning, requests,
    input tokens (and how many should come from the cache), output tokens and
    cost "now" and "batch", from the model list's prices (OpenRouter lists a
    model's batch variant as `<id>:batch`; its price is folded into the model
    as `batch`). `-1`: price unknown. Reasoning tokens are not counted. The
    studio shows it as a table, then "Translate now" or "Run as a background
    job" (the default) and "Start".
  - **Start** (`POST /api/items/{key}/subtitles/translate`
    `{"lang", "reference", "mode": "now|batch", "regenerate"}` → `202 {"job"}`).
    A "now" job opens its draft in the studio when done; a batch job is
    listed under Jobs and the studio links to it.
  - **Steps** (`internal/ai/pipeline.go`), each with its own model and
    reasoning setting (below):
    1. **prepare**: one request reads the whole script and answers the
       translation **bible** as JSON (characters with gender, how each
       addresses another (tu/vous), a glossary of names and terms with their
       fixed translation, tone, running jokes). It is kept per film, or per
       **season** of a show for episodes (#90: `ai_bibles`, key
       `show:<rating key>:season:<n>`; characters and terms change between
       seasons), so the next episode reuses it at no cost.
    2. **translate**: chunks of 100 cues (a real episode drifted at 300),
       each request repeating its own cues' text after the cached script (with
       only their numbers a model loses its place), with a stop sequence at
       the next chunk's first number (`\n101|`) so a model that runs on is
       cut there. The answer is `n|text` lines (a
       line break inside a cue as `\n`), one per cue asked; a chunk that left
       cues out is retried once naming them, and after that up to max(2,
       10 %) missing are kept empty. A chunk whose translations **moved off
       their cue numbers** is retried too: over windows of 20 cues, the
       lengths of source and translation stop correlating (Pearson r < 0.4)
       twice in a row (on a real episode, aligned windows were ≥ 0.65 and
       shifted ones < 0.3; windows of cues of about one length are skipped).
       A translate retry runs with reasoning `low` when the step's is `none`,
       with 16k more output tokens for it (a real retry spent 12k reasoning
       and had none left to answer). A retry that reasons until its token
       limit and writes nothing gets a third try, one effort lower (`low` →
       `none`), instead of failing the job (#201: 3 of 62 retries at `low` on
       DeepSeek V4.1 Flash spent all 20k tokens thinking).
       On the last try shifted lines are kept, and the review realigns them.
    3. **checks** (Go, free): at most 2 lines of 42 characters, about 17
       characters per second (from the reference's durations) unless the
       source cue is nearly as fast (a translation is flagged only when it is
       also 20 % faster than its source: fast dialogue is fast in the source
       too), no cue missing
       or left untranslated (identical and at least two words), balanced
       `<i>` tags, the bible's glossary terms used.
    4. **review**: by default (#181, `ai_subtitle_review_scope` `doubtful`)
       only the **doubtful** cues: a check flagged them missing, untranslated,
       without a bible term, or over 20 characters per second (a line too long
       or with too many lines is left to escalate, and a cue between 17 and 20
       characters per second is not condensed: cosmetic). The prompt asks for
       real errors only, no rewording or condensing for style; with no
       doubtful cue the step makes no request. On a 1,050-cue episode with
       DeepSeek V4.1 Flash (reasoning low) this cut the review's estimate from
       about 27k to 7k output tokens. `flagged` (#90) reads every flagged cue
       plus 1 in 20 (cue 10, 30, …: a meaning error the checks can't see may
       still be caught); a job from before #181 has it. These reviews
       sends **no script**: its prompt is the rules, the bible and each cue as
       `n|source|draft|flags` with the source line before it (the script
       would cost more than the cues). `all` reads every cue, with the script
       prefix, in chunks of 600 cues;
       the model answers **corrections only**, `n|text|reason` (or `NONE`):
       meaning, address, gender, names and terms, wording (not with
       `doubtful`), flagged cues. The estimate expects `doubtful` to read 5 %
       of the cues, `flagged` 1 in 6 plus the sample; calibration corrects both.
    5. **escalate**: only when cues still break a rule other than reading
       speed or the glossary (missing, untranslated, too many or too long
       lines, tags): one request rewrites them. It doesn't start with the
       script: its prompt is the rules, the bible and each cue with its source
       line (a few cues shouldn't pay for the whole script).
    **Structured output** (#45): when the step's model lists
    `structured_outputs` in its `supported_parameters` (model list), the
    request sends `response_format` `json_schema` (strict) with the step's
    schema: the bible for prepare, `{"cues": [{"n", "text"}]}` for translate
    and escalate, `{"cues": [{"n", "text", "reason"}]}` for review (an empty
    list when nothing needs fixing), and no stop sequence. The JSON answer is
    read as the `n|text` lines would be; other models keep the text format.
    **Output room** (#52): reasoning tokens count in `max_tokens`, so a step
    whose reasoning isn't `none` (the model's default included) gets 16k more
    on top of its answer (a review with reasoning medium on Haiku 5.5 spent
    all of 16k thinking and answered nothing). An answer cut off by the limit
    (finish reason `length`, or the provider's own, e.g. Anthropic's
    `max_tokens`) is retried with 16k more again. One cut off **before any
    text** (all reasoning) is also retried one reasoning step lower (#178:
    high → medium → low → none, the model's default → low): a real review
    at `low` with DeepSeek V4.1 Flash spent all 32k thinking, then 24k on an
    identical retry. The budget itself was not cut: it is unchanged since #52.
    **Prices** follow the model list's `overrides`: a request of
    `min_prompt_tokens` or more (cache included) is priced at the override
    (e.g. Haiku 5.5: 5× from 100,000 prompt tokens), in estimates (per
    request) and in what a job spent at the listed prices.
    A step whose model is `off` is skipped (translate can't be). An answer
    that can't be used (not the format asked, a cut-off answer) is tried a
    second time with the reason; a second failure fails the job.
  - **Prompts**: every request starts with the same prefix (the rules, the
    target language's conventions, the work: title and year, show and SxxEyy,
    synopsis, main characters from TMDB; then the **whole source script** as
    `n|text` lines), so providers serve it from their cache; Anthropic models
    get `cache_control` on it with a **1-hour** TTL (batches run when the
    provider gets to them, often more than the default 5 minutes apart; cache
    writes are priced at the model's 1-hour write price). The request's own message comes after it: the
    bible and which cues to translate (the script is not repeated), or the
    draft to review. Each step sends its reasoning effort (`reasoning.effort`,
    `none` by default for translate, review and escalate: reasoning tokens are
    billed as output). Review and escalate moved from `low` to `none` in #184:
    a paired test on a 934-cue episode (one DeepSeek V4.1 Flash draft reviewed
    twice, scope `doubtful`, chrF against a human French track) gave $0.0049
    and 33 corrections at `low` (the review spent its 32k reasoning and was
    retried at `none`) against $0.0011 and 25 at `none`, with chrF 56.41 and
    56.50 for a draft at 56.52 (on the cues changed: 56.27 and 58.24). A
    Balanced preset seeded from the old defaults and never edited follows
    (migration 0039), unless that setting was chosen.
    A source written in capital letters (more than 80 % of its letters:
    broadcast captions) is written in sentence case **in Go** before it is
    translated (models don't do it reliably): lower case, a capital where a
    sentence starts, "I" in English, and names as written (each word of the
    TMDB and bible characters, the bible's glossary terms as whole phrases),
    once the bible is known. Runs of spaces (caption positioning) are
    collapsed in what is sent.
  - **Roll-up captions** (live TV, concerts: a new cue for every word, each
    repeating the screen so far) are merged into whole lines first, for the
    estimate and the translation: when at least half the cues grow into the
    next one (within 1 s, same lines with more words on the last), each run
    becomes one cue with the new line, from its first word to the end of that
    screen, without the line that scrolled up. The studio says so ("7,754 cues
    merged into 1,437 whole lines"); the draft keeps the original track as
    its reference.
  - **Song lyrics are not translated**: a line with ♪ or ♫, or one that goes
    on with a lyric wrapped over several cues (the line before has words after
    its last note, within 2 s), is kept as it is in the draft and never sent to
    the model; the estimate counts only the other lines and the studio says
    how many lyric lines are kept.
  - Finished translations are cached per item, reference stream, language
    and set of step models and reasoning (`ai_subtitle_translations`): the
    same translation again is ready at once at no cost (unless `regenerate`).
    The draft's source reads "AI translation (models) of track #N, job #J",
    and its file is saved to Plex as "Title (AI).fr.srt".
- **AI match check** (#20, "✦ Is it the right episode/film?" since #123, on a draft not
  made by AI, `POST /api/items/{key}/subtitles/drafts/{id}/match`): up to 40
  cues aligned with a reference cue, spread over the subtitle, are sent as
  pairs; the model lists the pairs that don't say the same thing. Those
  lines get the `meaning` issue (a warning) until their text is edited; the
  result is kept with the draft (`ai_mismatches`, `ai_checked_at`). Many
  mismatches point to the wrong film or release.
- **Upload:** `.srt`, `.ass`/`.ssa`, `.vtt`, at most 2 MB; UTF-8, UTF-16 (BOM)
  or Windows-1252/ISO-8859-1, converted to UTF-8. ASS italics/bold become
  `<i>`/`<b>`; other overrides are dropped.
- **Candidates** (#108, on a click; listing only reads): since #136 (storyboard
  04f) "Pick another file…" on a draft made from a file (a download or an
  upload), and "Find a subtitle…" on top only for an item without a readable
  reference, which Find subtitles can't time:
  - **Search by hand** (#174, storyboard 13c): the same dialog's second mode,
    also on top as "Search by hand…" and linked from a Find subtitles row
    (`?find=hand`): words (filled with the show's or film's title), season and
    episode for an episode, searched on OpenSubtitles.com only (Plex's search
    takes no words; `GET …/candidates?lang=&q=&season=&episode=`). Ranked as
    below; a name for another show, episode or film stays listed, last, with
    what it says. Searching is free; "Try this one" downloads, as below.
  - **Plex's own search** (no key): Plex asks OpenSubtitles through its
    servers. Its `score` is shown; it can't tell a hash match. "Try this one"
    makes Plex download the file onto the item (a Plex write, see "Editing in
    Plex"), Metadatarr reads it back, aligns it and creates a draft. The raw
    download stays in Plex as its own track (uploaded by Metadatarr when Plex's
    copy is transient, see "Editing in Plex"); the studio says so, and it can
    be deleted from its chip (#37).
  - **OpenSubtitles.com** (optional): `opensubtitles_api_key`, and
    `opensubtitles_username` / `opensubtitles_password` for a login (all
    secrets; with a login, downloads count on the account and the studio
    shows the daily quota left). One search by **movie hash** (file size +
    64-bit sums of the first and last 64 KB, read through Plex with two
    `Range` requests on the Part key), IMDb and TMDB id and language; the
    title or file name is searched only when Plex has no id. Searches are
    cached in SQLite for 24 h (`opensubtitles_searches`); requests are
    throttled (4 per second), 429/5xx retried with backoff. A download costs
    one of the daily quota, so it happens only on "Try this one".
  - **Ranking:** hash match, then a result whose name doesn't name another
    episode or film (#88: `name_check` `same|other` and `name_says`, e.g.
    `S03E05`, on each candidate; the studio still lists them), then release-name similarity to the movie's file
    name (word overlap, in tenths), then frame rate (same as the video stream,
    unknown, different), then downloads (Plex: score).
  - After a poor sync, "Try the next one" takes the next candidate in one click.
- **Translate a selection with AI** (#46, #119): the table has a checkbox per row,
  per season (its group row) and for every row shown. "✦ Translate with AI…"
  opens the plan sheet (as the list's). **The plan lives on the server** (#222,
  storyboard 18, `specs/222-async-plan-estimate/`): opening the sheet creates it
  (`POST /api/subtitles/translate/plans` `{"items": [{"rating_key", "lang"}]}`; the
  same selection reopens the open plan), and the server prices its items in the
  background, 2 at a time, one plan at a time (free, no AI call, nothing written
  to Plex), so the sheet only shows the progress and can be closed or the page left.
  What pricing reads from Plex, the reference cues of an item and language, is kept
  in `ref_reads` (migration 0042; dropped when the reference stream changes, or
  after 30 days) and reused by pricing again, by Start and by the single-item
  estimate (`GET /api/items/{key}/subtitles/translate`). `GET …/plans/{id}` gives the
  state (`pricing`, `priced`, `starting`, `started`), one group per show or film
  with its preset (changeable for this job: `PATCH …/plans/{id}` `{"preset":
  {"<show or film key>": id}}` prices the group again at once) and cost, the total,
  the projected total while pricing and the items skipped (e.g. no reference). The
  plan stays until started or discarded (`DELETE`, or 7 days): on Jobs (step "Plan",
  "120 / 195 priced", *Running* then *Waiting for you*, cost "~$3.05") and on its job
  page `/jobs/batch/{id}`. **Start is one request** (`POST …/plans/{id}/start`
  `{"review_all", "read_pgs", "limit"}`): the server makes the jobs of the plan's
  batch, one per item (`POST …/subtitles/translate` still starts a single item with
  `{"lang", "reference": 0, "read_images", "auto_write":
  true, "preset"}`; the item's AI translation preset, or the one picked in the plan
  for this job (#180), picks the steps and the mode), and the page opens
  the plan's job page. While pricing, Start reads "Start when priced · up to $X"
  (X = the projected total + 25 %, rounded up to the cent): the server starts the
  jobs when pricing ends at or under X, else the plan waits on Jobs ("Priced $4.10,
  over your $3.83 limit") for a new Start. **Written without a review** (#119): with `auto_write`, a finished
  translation whose AI checks score (#158: the same score as a download, below
  "AI checks score": its sync against the reference and the AI match check's
  confidence, stored on its draft and shown on the job page; a failed check
  leaves it for review) reaches
  `subtitle_ai_checks_min` is uploaded like a download with AI checks
  ("Written by AI checks", with that score); the others, and every one with
  "Send every one to Review instead" (no `auto_write`), wait in Review. The
  studio's own Translate never writes. Jobs started together are
  sent together: the worker groups the pending requests of every batch job
  by model into one OpenRouter batch per step. Each job ends as a studio
  draft, applied from the studio as usual, unless written as above.
- **Find subtitles** (#38, #115, #136, `/subtitles/batch`): "Find subtitles (N)…"
  in the list's selection bar for the selected rows (#59); the plan starts `POST /api/subtitles/batch` `{"keys":
  [...], "source": "plex", "mode": …}` (the API still takes `"opensubtitles"`). Rows with no subtitle, *Out of sync* or *Measure
  failed* are taken (the page is titled "Find subtitles"); the others are
  left out, and an item with an embedded subtitle in the language is skipped.
  `"mode"` (#94): `"manual"` (default, every file waits for review) or
  `"ai_checks"` (**Write good matches to Plex**, refused with `409` until an
  OpenRouter key and a subtitle model are set): the item's best timed draft gets
  the AI check (below, "AI checks score"); a `wrong_file` verdict deletes the
  draft and the next result is tried ("the AI check says every file found is
  for another film or episode" when none is left); a score of 85 or more, with
  the sync at the threshold, is uploaded like the save route (the selection
  put back, the item refreshed and its checks recomputed): status `written`.
  Otherwise the draft waits for review with `ai_score`, `ai_verdict` and
  `ai_reason` (`ai_score` -1: not checked, e.g. the AI call failed).
  **Where each track came from** (#100): a draft written to Plex records
  `written_by` (`you`: the save route, checked by you at once; `ai_checks`: this
  batch), `ai_score` and `checked_at`. The studio shows a card for each track
  written by AI checks and not checked yet (its score, file, sync, when):
  **Keep · checked by me** (`POST …/drafts/{id}/keep`, local only), **Check**
  (opens it) and **Reject…** (the track's delete, confirmed); and "All subtitle
  tracks" with each track's origin: ✦ Written by AI checks, ✦ AI translation ·
  checked by you, Downloaded · checked by you, Not from Metadatarr.
  Applying a draft that replaces an out-of-sync subtitle selects it in Plex
  (the old track stays; delete it from the studio). An episode with no result
  under its own ids is searched again under its show's ids with its season
  and episode numbers (`parent_imdb_id`, `parent_tmdb_id`, `season_number`,
  `episode_number`); an empty search answer is never read back from the cache.
  While the batch is paused on the download quota, its waiting rows show
  "⏸ Waiting for the quota" and the resume time (`work.until`), not a search.
  Once done, "Retry skipped (N)" (`POST /api/subtitles/batch/retry`
  `{"keys": []}`: every skipped row, or those listed) searches the skipped
  rows again. The page shows progress only (#136, storyboard 04c): written,
  waiting in Review, skipped, and "Review the N waiting" opens the review queue,
  where each draft is validated or rejected. One job at a time, in the
  background, one item at a time. With OpenSubtitles.com as the source it reads
  Plex only, except the uploads of `ai_checks` mode above:
  - needs OpenSubtitles.com (`409` otherwise), unless started with Plex search;
  - **with Plex search** (#65; the plan's default since #115)
    sends `"source": "plex"` (no OpenSubtitles.com key or
    quota needed, never paused). Plex only hands over a result's file by
    attaching it to the item, so this source **writes to Plex in the
    background**: per item, up to 3 of Plex's search results (ranked as in the
    studio) are downloaded by Plex (`PUT …/subtitles?key=`, the selection
    restored, as "Try this one"). A file whose raw sync score reaches the
    threshold **stays in Plex** (a transient download is uploaded as the
    item's own track first, as "Try this one", #71) and the item ends *kept*
    ("✓ Kept in Plex · N %"); any other is dropped by Plex on the restore when
    transient, else deleted again (`DELETE /library/streams/{id}`; Plex
    gives a downloaded stream a new id once it has landed, so the item is
    re-read and every external track it did not have before is deleted) and
    only its aligned version may become the item's draft, as below. A delete
    Plex refuses ("Allow media deletion" off) skips the item with that reason.
    The item is then refreshed and its sync measured again. A download Plex
    finishes after the 30 s wait is not deleted (it shows as a track in the studio);
  - **what each row got** (#174, storyboard 13a–13b): a row says what the
    job is doing on it now ("Downloading result 2 of 3", "AI check"), where it
    was searched ("Plex: 9 · OpenSubtitles.com: 49, by words: no id matched"), and
    keeps every search result with what happened to it (not tried and why,
    failed, tried with its sync, rejected by the AI check, best, kept, written;
    `subtitle_batch_items.results`, `GET /api/subtitles/batch/items/{key}/results`)
    until the list is cleared or the row retried. A result's "Try this one" opens
    the item's Subtitles tab (`?try=source:id`), which downloads it into a draft;
    a skipped or poor row has "Search by hand…";
  - **release names first** (#88, as the iOS app): a result whose file or
    release name names another episode or season (`S03E05`, `3x05`,
    `Season 2`) or, for a film, a year more than one year off (a year in the
    title doesn't count) is never downloaded, unless it matches the file's
    hash; so is, for an episode, one whose words before its number lack a
    word of each of the show's titles (title, original title, sort title;
    "The.Pitt.S01E06" or "This.City.Is.Ours" for "Law and the City", #172, #175), except an OpenSubtitles.com result found under
    the episode's or its show's ids. When every Plex result is rejected that way
    and OpenSubtitles.com is configured, the item goes on there, as when Plex
    finds nothing; when every result is, the item is skipped ("every result
    names another episode, show or film (S03E05, The Pitt, 1984)");
  - an episode without IMDb/TMDB ids of its own is searched on
    OpenSubtitles.com by its show's ids with its season and episode numbers
    first (a free-text query on the file name only when that finds nothing:
    it matches the same episode number of any show, #172);
  - Plex's subtitle search and its download request are given up after
    **20 s** (with its subtitle quota used up, Plex can hang for minutes); a
    Plex-search batch then goes on with OpenSubtitles.com for that item when
    it is configured (the skip reason starts with Plex's failure otherwise), and
    so it does when Plex's search answers with no result (#115);
  - per item: the reference track (as in the studio; a whole-file read of an
    embedded one is waited for, up to 30 min), the OpenSubtitles search,
    ranked as in the studio, then up to **3** downloads, best first, each
    aligned and scored, until one reaches `subtitle_sync_threshold`. Only the
    best is kept, as a studio draft;
  - each item ends *ready* (draft ≥ threshold), *poor* (best draft below it,
    "best of 3 candidates scores 62 %, below 80 %"), or *skipped* with a
    reason: no readable reference ("can't verify the sync"), no candidate,
    already has a subtitle, Plex or OpenSubtitles unreachable;
  - when the download quota runs out the item stays pending and the job is
    *paused* until the account's reset time (else the next midnight UTC):
    "Paused: quota resets at HH:MM", "Resume now" (`POST /api/subtitles/batch/resume`)
    retries at once. Progress is in SQLite (`subtitle_batch`,
    `subtitle_batch_items`, the downloads tried per item), so a restart resumes it;
  - the run's list (`GET /api/subtitles/batch`, polled): poster, title,
    release and source, sync %, the reason, and its state (*Written by AI
    checks*, *Kept in Plex*, *Waiting in Review*, *Skipped*); a click on a row (or its title)
    opens the item's subtitle studio on its draft, whose Back returns to the
    list (Ctrl/⌘ or Shift: a new tab). Nothing is applied from this page. `DELETE /api/subtitles/batch` stops
    the job and clears the list (the drafts stay).
- **Plex sync** (#114, reads; #69 starts the analysis): once Plex has run its voice-activity
  analysis (`hasVoiceActivity` on the Media), it marks the tracks it can
  re-time `canAutoSync` (external text tracks only, not embedded or image
  ones). On those, a "Plex sync" button makes a draft from Plex's re-timing
  (`GET /library/streams/{id}.srt?autoAdjustSubtitle=1`). The draft keeps
  Plex's timing (the original file is its "before"), shows Plex's score next
  to our alignment's, and "Reset to auto-alignment" switches to ours. It needs
  no reference track: Plex's timing then can't be scored, so the draft is
  judged on the film's length like any draft without a reference, plus the
  right-film check below.
  **What Plex's answer means** (#73, measured on PMS 1.43.5, on an analysed
  film): Plex applies **one constant shift** to the whole file, in 0.5 s
  steps, never per line (so it can't fix drift). Its own French subtitle came
  back shifted −0.5 s; the same shifted +3 s came back −3.5 s (the same
  −0.5 s in the end); the French subtitle of another
  film came back **unchanged**, with no error, still unchanged a minute later.
  So a track Plex leaves unchanged is shown as a **warning** ("Plex found no
  match: this may be the wrong film"), never as a pass. Without a reference a
  shift of at most 0.5 s counts as in sync only when the right-film check says
  *right film*: the track (its stream id) is then **validated** automatically.
  A larger shift means the track on Plex is off: save the draft, then run Plex
  sync on the new track. A "Mark as validated" button (`POST …/validated`,
  local only, nothing in Plex changes) records a track the user checked by hand.
  A validation holds for that stream id only: a new file (another stream) is
  not validated, and the list shows it under *No reference* again.
  **Right-film check** (#73, free, no AI, `subtitles.CheckNames`): the TMDB
  top-billed character names (movie, or the show for an episode; up to 15,
  cached in `tmdb_entities.characters`; entities cached before that column
  existed are refetched by the next scan, migration 0029) are lowercased,
  accents folded, split into words; hyphenated names match with a hyphen, a
  space or neither ("Jean-Luc" = "jean luc" = "jeanluc"); words under 3 letters,
  numbers and generic words (Lady, Uncle, Aunt, Maid, Young, Mother, Count,
  Ms, Narrator, Himself, …) are dropped. Whole-word mentions in the subtitle
  are counted: **right film** at 10 mentions or more, **wrong film** at 2 or
  fewer with at least 2 usable names, else **can't tell** (no usable names:
  documentaries, concerts; or 3 to 9 mentions). Prototype on two real films: each subtitle named most of
  its own film's characters (one 7 of 11, 62 mentions; the other 1 of 2, 39
  mentions) and none of the other's. Not measured on episodes, where the
  cast names are often thinner.
  The analysis runs as Plex's scheduled task ("Generate voice activity data"
  on). The studio no longer asks Plex to run it (#121: "Ask Plex to analyse
  the voice", #69, and its route are gone; it changed nothing a reviewer could
  see); `voice_activity` in `GET …/subtitles` still says whether it ran. On PMS 1.43.5 it fixed a constant +7.5 s offset (90 %,
  ours 92 %) but left a 4 min 34 s offset unchanged (57 %, ours 97 %): a
  second opinion for small offsets, not a replacement. On a film with no
  subtitle at all (#69), a copy shifted by +5 s came back exactly on time
  (every line −5.000 s), and the unshifted file was left unchanged.
- **✦ AI check job** (#157, storyboard 10f): from the list's bar ("✦ Check
  with AI…") or the item's Subtitles tab (a batch of 1), the plan lists its
  steps and starts `POST /api/subtitles/check` `{"keys"}` (409 while one runs
  or without AI; `GET` returns the job and `checks_min`, `DELETE` stops and
  clears it; one job at a time, in memory, listed on the Jobs page as kind
  `ai_check`, page `/jobs/check`). For each item: **measure the sync** of the
  subtitle Plex plays as it is (free; an embedded one counts 100), **the AI
  reads its lines** (the same check as above, about 30 lines aligned with the
  reference), and the **final score** (the AI checks score above, on the sync
  as it is) is saved (`subtitle_ai_checks`, migration 0036) with the sync,
  verdict, confidence, lines read and doubted, and cost. Items with no
  library-language subtitle, no reference, a PGS reference not read yet, or a
  track that can't be read are skipped with the reason. **Nothing is written
  to Plex.** The score counts while the checked track is the same: the list
  row gets `ai_check` (its badge "In sync · ✦ 88"; a row in sync scoring under
  `subtitle_ai_checks_min` moves to *Needs attention*), and the Subtitles tab
  shows it (`GET …/subtitles` `ai_check`).
- **AI checks score** (#84; the iOS app calls the batch "Download with AI checks"): one
  number for a downloaded file or a finished AI translation (#158: the same formula
  everywhere) timed against a reference, from the quality
  score below (sync) and the AI match check's confidence (0–1, as a
  percentage): their mean, rounded half away from zero. A `partial` verdict
  caps it at 84; a `wrong_file` verdict rejects the file and the next search
  result is tried. With the plan's AI fix (#155) the sync score is measured
  again on the fixed file before the AI checks score is counted. Without a reference there is no AI checks score: the file
  waits for review. In a Find subtitles run set to **Write good matches to Plex** (the
  plan sheet says what it will do; its Start is the confirmation), a file
  scoring **85 or more** (on the server the setting `subtitle_ai_checks_min` /
  `METADATARR_SUBTITLE_AI_CHECKS_MIN`, 70–100, default 85, #102) is uploaded to Plex as the item's own track with no
  review, Plex's subtitle selection is put back, and the item is read again;
  points and the score change count only after that read. The track is then
  "Written by AI checks": the user can keep it (verified by you) or reject it
  (the track is deleted after a confirmation). Below 85, and in a run set to
  **Send every file to Review**, nothing is written until the
  user validates the file in the review queue. Find subtitles does this when started
  in `ai_checks` mode (#94). The AI check is the iOS prompt: 10 consecutive
  reference lines (with letters) around 15 %, 50 % and 85 % of the reference,
  each with the draft line aligned with it and the gap, one user message
  (`index|reference|line|gap`), `max_tokens` 150, temperature 0, reasoning
  `none`, answer `{"verdict", "confidence", "reason", "bad"}`; an invalid answer
  is retried once, with 4,000 tokens when it was cut off (#203: DeepSeek V4.1
  Flash, the subtitle model's fallback, thinks by default and spent all 150
  tokens thinking). A translation whose check could not run waits in review,
  its job log saying why (not a score of 0). Translations held before that
  fix (log "left for review: AI checks 0 < N", draft unscored, auto_write) are
  checked again once at start-up and written when they reach the minimum (#205).
- **Alignment** (`internal/subtitles`, pure Go): speech activity of both
  tracks in 100 ms bins, FFT cross-correlation for each frame-rate ratio
  (1, 25/23.976, 24/23.976, 25/24 and their inverses), refined to 10 ms, then
  a **split fit**: dynamic programming over the strongest offsets, each
  change of offset costing 4 s of overlap, for releases with extra or missing
  scenes. The fit is shown as e.g. `×1.043 (25 → 23.976 fps), -2.5 s, cut at 41:12 (+30.0 s)`.
- **Quality score** (0–100): the mean of the share of reference speech time
  covered and the share of proposed lines that overlap a reference line.
  Sound descriptions with no reference line (SDH: each line wholly in
  `<i>…</i>`, `[…]` or `(…)`, or a ♪ lyric) are normal: they are not flagged
  and don't count in that share.
  Below `subtitle_sync_threshold` (default 80) it is "Poor sync" and saving
  needs an explicit override.
- **Per-line issues:** empty, overlaps the previous line, < 0.8 s or > 7 s on
  screen, more than 2 lines, a line over 42 characters, more than 21
  characters per second, no reference line at that time.
- **Screen** (as wide as the library page, #37; storyboard 03c, #121): header
  (poster, title, then **the actions on top**: Find subtitles… (the list's plan
  for this item; "Find a subtitle…" in its place without a readable reference), ✦ Translate…, Upload a file, Write by hand;
  the media file name with a copy button, or for an item Plex holds more than
  once a **version switch** (`versions` in `GET …/subtitles`: each file's
  resolution, name and part ids) whose chosen file's tracks the tabs show, the audio / embedded / external flags as in
  the overview, one per language with each track on hover, so a full and a
  forced track, or two versions of the file, show once; reference picker,
  sync quality, saved state). Right under it, the **external subtitles in the
  target language are tabs** (#121), `▶ 🇫🇷 French · 86 %` over "in Plex · where
  it came from"; the open tab's panel says its sync, whether Plex selected it and
  its origin, with its actions (Plex sync, Mark as validated without a
  reference, Delete from Plex…), and the editor below shows it: their score as is against the
  current reference (`GET …/subtitles/scores`, red below the threshold, `—`
  when not measured); a click opens the track's draft (made from it the first
  time), Delete from Plex… deletes it after a confirmation (see "Editing in
  Plex"); after a save the new track is the selected chip, and a click on the
  open chip closes it. The track Plex plays is marked `▶ Plex`, and a line says
  which subtitle in the language Plex has selected (external, in the file, or
  none). Drafts no track stands for (an upload, a download, an AI
  translation) are dashed `✎` tabs beside them, whose panel discards one; there is no
  separate drafts list. With no draft, the studio opens on none: the
  user picks a source. "✍ Write it by hand" (with a reference) starts a draft
  **written by hand** (`blank=1`): the reference's timing with empty lines to
  fill in, a count of the lines written, and empty lines never saved
  (`FormatSRT` skips them).
  Then the toolbar (Undo, Redo, Reset to auto-alignment, **Reset to the
  original file** (#123: the file's own timing and text, one undoable edit),
  the draft's saved state, "✦ Is it the right episode/film?" (the AI match
  check, with its last result), Download .srt, Save to Plex…) and **one synced
  view** (#123, storyboard 03d; it replaces the drift graph, #92, and the
  timeline, which a review found hard to read and out of step) with one
  toolbar ("Sync · 21:00 – 21:20", ◀ ＋ － ▶ Whole film): a **whole-film ribbon**
  (green in sync, red where a matched line is more than 0.3 s off its
  reference line; three or more lines in a row off on the same side are a
  **slip**, drawn with "+2.1 s late"), "Whole film · 3 stretches are late, the
  rest is in sync" and **Fix the N stretches** (each slip shifted by its median
  offset, those lines only, undoable), the visible window marked on it; then
  the lanes on that window's time: the reference (named by its language), the
  subtitle and the original file (the file's own timing), the fit's offsets
  and cuts drawn on them, matched / missing / extra lines told apart by colour
  *and* dashed borders. **Zoom by zone**: drag across the ribbon or the lanes to
  zoom in on that stretch (a click on the ribbon goes there), double-click to
  zoom out, Ctrl + wheel zooms, Shift + wheel moves. Blocks wide enough show
  their **text**; a hover shows the whole line and its times; the selected line
  is named under the lanes, with **▶ Watch this moment** (#125, storyboard
  03e, as the iOS app's clip; also under a zoomed view with no line selected,
  and in the whole-film view, where it plays the first line, #168):
  a dialog plays 30 s of the real video from 5 s before the line, the reference
  line on top (blue, can be hidden) and the draft's line at the bottom, drawn
  over the picture from the film's time, with "−0.5 s / +0.5 s" moving the
  draft's lines of those 30 s (undoable; nothing goes to Plex from there). The
  video is Plex's HLS transcode (720p H.264, AAC, the chosen version's media
  index) **streamed through Metadatarr**: `GET
  /api/items/{key}/clip/start.m3u8?at=&version=` starts a session (an id the
  server makes, kept 30 min) and answers its playlist, and `GET
  /api/items/{key}/clip/session/{session}/…` proxies its playlists and
  segments, only for a session this server started for that item; playlist
  URIs are rewritten to those routes without the token, which never reaches the
  browser. Read-only for the library. The browser plays it natively or with
  hls.js (loaded only for the dialog). **One clip at a time** (#148): starting
  a clip first stops the sessions still alive (`GET
  /video/:/transcode/universal/stop?session=`), closing the dialog stops its
  item's (`DELETE /api/items/{key}/clip`), and a start Plex still refuses with
  HTTP 400 is retried once after Plex's `/video/:/transcode/universal/decision`
  (as Plex Web does). **▶ Check on video…** (#168, storyboard 11a–11c), the
  final check on the real video: on the item page's Subtitles tab, next to
  "Save to Plex…" and on the open Plex track's row (a track already in Plex
  too), the same dialog over a few moments in film order: the start (first
  line), up to 3 doubtful lines spread over the film (AI meaning mismatch
  first, then no reference line, then the other issues), the middle and the
  end (last line), moments in the same 30 s merged. Chips name each moment
  (✓ once checked); Previous / Next, "✓ Looks right · next"; a moment Plex
  can't stream offers Try again / Skip. The last one opens a summary ("5 of 6
  moments look right", Watch again, Done) whose checkbox marks the track as
  checked when it can be: an AI checks upload not checked yet ("Keep · checked
  by me") or a track without a reference ("Mark as validated"), both local.
  Nothing goes to Plex from the check. The review queue and an AI job's page show the same view, with the same button (#147, storyboard 06a–06d), the clip on the version that holds the draft's reference track; an AI translation, which has no Sync view (its timing is the reference's), offers it in the selected line's card, and its dialog has no nudge buttons. Then a
  side-by-side line list (time, with the downloaded time and the shift under
  it when they differ, reference text, proposed text, issues). The list
  follows the timeline's window ("142 lines between 12:33 and 22:57"): **5
  random lines** by default, drawn again only when the window or the draft
  changes or on "🔀 Other lines", "Show all N lines", and the filters
  *All* / *⚠ Warnings* (no reference line, AI mismatch) / *✕ Errors* (the
  other issues) with their counts in the window, which list every matching
  line. A click on a block in the sync view lists and scrolls to its line.
  Editing: text, start/end timecodes, split, merge, add, delete, drag a block
  (or its edges) in the sync view, arrow keys on a focused block, "shift this
  and every later line", "snap to reference", undo/redo. Edits are saved to
  the draft (SQLite) after a short pause; the score and issues come back
  with each save. "Download .srt" works at any time.
- **API** (all behind the session):
  - `GET /api/subtitles`: the overview rows (movies and episodes, target language, whether the scan saw it, last check) and the threshold.
  - `POST /api/items/{key}/subtitles/sync`: check one movie or episode (read only), store and return the result.
  - `GET /api/items/{key}/subtitles?lang=`: tracks, the media files' names (`files`, no path), default reference, whether the language exists, drafts; each track says whether Plex can re-time it (`can_auto_sync`), and `voice_activity`: Plex has analysed the voice of a version.
  - `GET /api/items/{key}/subtitles/scores?lang=&reference=`: each external track in `lang` scored as is against the reference (`{"reference_id", "scores": {"<id>": n}}`, read only; `409` without a readable reference).
  - `POST /api/items/{key}/subtitles/validated` `{"lang", "stream"}`: mark a track as validated by hand, without a reference (see "Plex sync"; local only). `GET …/subtitles` returns `validated`, the track validated in `lang` (0: none), and each overview row `validated` (`auto` or `manual`) with the state `validated`.
  - `DELETE /api/items/{key}/subtitles/streams/{id}`: delete an external track from Plex (see "Editing in Plex"); returns the item detail.
  - `GET /api/items/{key}/subtitles/candidates?lang=`: both sources ranked, each source's error, the movie's release name and fps, whether OpenSubtitles.com is configured, its quota (with a login).
  - `POST /api/items/{key}/subtitles/drafts` (multipart `file`, `stream` = an external track's id, or `candidate` = `plex:<key>` / `opensubtitles:<file id>`; `lang`, optional `reference`; `plex_sync=1` with `stream`: Plex's re-timing, kept as is): get the file (a candidate is downloaded now), parse, read the reference, align (kept as is when the item has no readable reference), store. An OpenSubtitles download returns `downloads_left`; Plex sync returns `plex_sync` `{"plex", "ours", "changed"}` (scores, only with a reference); without a reference `{"changed", "shift_ms", "names", "validated"}` (`names`: the right-film check, `{"verdict": "right"|"wrong"|"unknown", "names", "found", "mentions"}`).
  - `GET|PATCH|DELETE /api/items/{key}/subtitles/drafts/{id}`: read (with analysis), replace the cues (`{"cues": [...]}`), discard.
  - `POST …/drafts/{id}/align` `{"reference_id"}`: re-align the original file (replaces edits).
  - `POST …/drafts/{id}/save` `{"forced", "hearing_impaired", "select", "override"}`: upload to Plex (see "Editing in Plex").
  - `GET …/drafts/{id}/file`: the draft as SRT.
  - `GET|POST|DELETE /api/subtitles/batch`, `POST /api/subtitles/batch/resume`: Find subtitles (above).

### Jobs (#40)

A page in the nav bar, **Jobs** (`/jobs`), with a badge counting the
running jobs (`running` of `GET /api/status`, see Navigation).
**One row per job, never per file** (#157, storyboard 10d–10e): a job is one
of four kinds, each with its own steps, shown as boxes on its page and listed
by the plan sheet that starts it: a **metadata batch** (Prepare, reads only ·
Your review: tick rows · Write to Plex; `/bulk`), an **✦ AI translation**
(Plan · Read the picture subtitles' text when needed · Translate · ✦ AI
checks · Write: 85 or more to Plex, the rest to Review), **Find subtitles**
(Search · Download & re-time · ✦ Check & fix · score · Write / Review;
`/subtitles/batch`) and the **✦ AI check** (Measure sync · ✦ AI reads the
lines · Final score; no write to Plex). Filters: kind, and state *Running*,
*Waiting for you* (a draft in review, a metadata batch to tick), *Done*,
*Failed*; columns job, kind, items, step, progress, state, cost. The
translations one plan starts share a `batch` id (`POST …/subtitles/translate`
`"batch"`, up to 64 letters, digits and dashes; `ai_jobs.batch`, migration
0035): they are one row, whose page `/jobs/batch/{batch}` shows the steps and
one line per item (its translation #, AI checks score, then: to Plex or to
Review). A translation started from an item page is a batch of 1 (its own
page `/jobs/{id}`). The list gives each finished translation its AI checks
score (`checks_score`). Find subtitles and the metadata batch say how many
items they hold (`items`) and whether something waits for you (`waiting`).

- **OpenRouter calls (#199, storyboard 16).** Both translation job pages have
  an *OpenRouter calls* panel under the steps: started at, elapsed, last
  answer; counts of requests *waiting* (not sent), *sending now* (sent
  directly, held in the worker's memory), *in a batch*, *answered*, *failed*
  (and how many were retried); one row per step (prepare, translate, review,
  escalate: model, direct or Batch API, reused bible, off in the preset, time)
  and one per OpenRouter batch (provider, answered of total, sent at, age, last
  checked, expiry). A batch with no new answer for 30 min (`ai.SlowAfter`) is
  *slow*: an amber "Waiting on <provider> for 1 h 04 min" with its expiry, and
  the Translate box says "waiting on <provider>". The Jobs list adds one line
  per AI row (what is out and where, the slow warning, or totals and duration
  once done). It reads SQLite only: the worker's once-a-minute
  `GET /batches/{id}` also stores `request_counts`, `expires_at`, when it
  checked and when the answered count last grew (`ai_batches.checked_at`,
  `progress_at`, `done_requests`, `failed_requests`, `expires_at`, migration
  0041). API: `GET /api/jobs/{id}` adds `"calls"`, `GET /api/jobs` adds a
  `"calls"` summary per job, and `GET /api/jobs/batch/{batch}` answers a plan's
  jobs with their `"calls"` (its page polls it every 5 s instead of the Jobs
  list, which also reads the OpenRouter balance).

A translation job is an AI subtitle translation (above). A finished job makes a studio
draft, saved by the user as any other, except a translation started from the
list's plan with `auto_write` (#119), which is uploaded when it passes the AI
checks.

- **Outcome (#138).** A finished translation does not say "ready": it says
  where its subtitle is, read from its draft (nothing more is stored).
  *uploaded*: the draft was written to Plex, by the AI checks (with the score
  it was written with) or by you from the review; *in review*: the draft waits
  for you; *draft discarded*: it was rejected, nothing written. The API adds
  `"outcome": "uploaded|in_review|discarded"`, `"written_by"` and `"ai_score"`
  to each job (lab runs have none). An `auto_write` translation logs what
  became of it: "written to Plex: AI checks 98 ≥ 85", "left for review: AI
  checks 71 < 85" or "not written to Plex (Plex refused the upload): it waits
  in review".

- **Modes.** *now*: requests go to `/chat/completions` at once, 4 at a time,
  at the normal price. *batch*: the worker groups the pending requests of
  every batch job by model into one **OpenRouter batch**
  (`POST /batches`, `{"endpoint": "/v1/chat/completions", "model", "requests":
  [{"custom_id": "job-<job>-req-<request>", "body"}]}`, at most 5,000), at
  about half the price, answered within 24 h (usually minutes). It **polls**
  them every minute (`GET /batches/{id}`; a webhook would need a public
  HTTPS URL) and stores the answers as soon as a batch is `completed`
  (`GET /batches/{id}/results`, paged; OpenRouter deletes them after 30 days).
  A failed, expired or cancelled batch fails its requests (each is tried
  twice). A batch refused for the balance (`402`) fails its jobs with "the
  OpenRouter balance is too low", and "Retry" resends it. A batch job's
  **prepare** request (the bible) is never batched: it is sent at once at the
  normal price (and estimated so), because every sibling of its film or season
  waits for that bible (#197: 188 episodes held for over an hour by one slow
  provider batch). A prepare request an older version put in a batch is sent
  at once too, and that batch's late answer is ignored.
- **State in SQLite** (`ai_jobs`, `ai_job_requests`: one row per request
  and try, with the message after the shared prefix, the raw answer, the
  tokens (input, cached, cache write, output, reasoning) and the cost;
  `ai_batches`; `ai_bibles`). The worker starts with the server and picks up
  running jobs and submitted batches after a restart; a "now" request cut off
  by a stop is sent again.
- **Estimate.** From the texts (about 3.5 characters a token), with
  **reasoning tokens** counted as output when a step's reasoning isn't `none`
  (#178): per cue sent, 120 at `low`, 150 at `medium` or the model's default,
  250 at `high`, at most 32k a request; prepare 3k, 6k or 12k. Then
  **calibrated** per step and model on the last 10 finished jobs, retried or
  failed requests included (retries are part of the real cost; at least 3 jobs
  per step and model): their real
  input and output tokens (retries and reasoning included) against what the
  estimate said for them, as factors kept between 0.5 and 5. The studio marks
  calibrated steps with ✓.
- **Cost.** A "now" request's cost is what OpenRouter reports. OpenRouter
  reports a batch's cost, not each request's: each request is priced from its
  tokens and the model's listed batch prices (cache reads and writes
  included), then the batch's real cost is shared out in that proportion. A
  job shows its estimate, what it spent, and the same at the listed prices.
- **Cancel** stops a running job: answers still due are recorded, not used
  (OpenRouter batches can't be cancelled). **Retry** restarts a failed job at
  the step it failed.
- **List** (`GET /api/jobs?state=running|ready|in_review|uploaded|failed|cancelled` →
  `{"jobs", "running", "spent_month", "balance"}`, the balance from
  OpenRouter's `GET /credits`, `null` when unknown): number, item, language,
  mode, step (and its requests done) or outcome ("● uploaded · AI checks 96",
  "● uploaded · by you", "◐ in review", "— draft discarded"), cost, last
  update, "Review" (in review) or "Open in studio" (uploaded). Filters: All,
  Running, In review, Uploaded, Failed, Cancelled. A click on a row opens its
  details (Ctrl/⌘ or Shift: a new tab). `"others"` (#59) lists the other
  background work as rows of the same table, filtered by the same states:
  the Find subtitles batch (*running* while searching or paused on the
  download quota, with when it resumes; *ready* when done, with its drafts to
  apply and skips) and the batch action (*running* while preparing or
  applying; *ready* while waiting for a review or done), each opening its own
  page (`/subtitles/batch`, `/bulk`); a *ready* one is listed under In review. The badge and `"running"` count them
  too; they need no AI key.
  **Retry several** (#150, storyboard 07): a failed job has a checkbox (no
  other row does), the header box selects every failed job listed, and a bar
  at the bottom shows how many are selected, the OpenRouter balance, Clear and
  "Retry N jobs" (`POST /api/jobs/retry` `{"ids"}`, 1 to 500 →
  `{"retried", "skipped"}`). Each is retried as on its page; one no longer
  failed is skipped, and the banner after it names the skipped ones.
- **Detail** (`/jobs/{id}`, `GET /api/jobs/{id}` → `{"job", "requests",
  "batches", "prefix"}`): the steps as a timeline (prepare reused, checks'
  flag count, escalate "nothing to do"), ending, for a translation, on **in
  review** then **uploaded** (storyboard 05a/05b): written by the AI checks it
  skips in review ("skipped: AI checks 98 ≥ 85"); otherwise in review waits for
  you (with the AI checks score against the minimum when `auto_write` held it
  back) and turns "checked by you" once you validate it. The job adds
  `"auto_write"`, `"checks_score"`, `"checks_min"` and `"held"` (the log line
  saying why it waits). While in review, the **review screen of its draft is
  shown in the page** (the same component as `/subtitles/review`: Validate,
  Reject, edit lines) and the cost, steps and log fold under it; once uploaded
  the page links to the studio. A lab run ends on "ready" (sample translated).
  Then the cost (estimate, spent, at the
  listed prices, share of input tokens served from the cache, reasoning
  tokens), then per step its model and reasoning and every request (cues,
  try, state, batch and provider, tokens, listed and actual cost, prompt and
  raw answer), the bible, the checks' findings, the review's and escalate's
  corrections (before, after, why), the shared prefix, the batches and a
  timestamped log. `POST /api/jobs/{id}/cancel`, `POST /api/jobs/{id}/retry`.

### Translation lab (#42)

`/settings/lab`, linked from the AI section of Settings: 1 to 4 configurations
(**variants**) of the AI subtitle translation tried on the same sample, then
compared, so models and reasoning are picked on measurements. It reads Plex
(the reference and a human subtitle) and calls the AI only on "Run"; it never
writes to Plex, and Settings change only on "Use in Settings".

- **What to test:** an item (searched among the movies and episodes), its
  reference track and the target language; a **sample** of the cues sent to
  the model: 100 from the middle by default, a range, or all of them; the
  bible (reuse a stored one, or make a new one, from the sample only); now or
  batch. Optionally a **human subtitle**: a readable target-language track in
  Plex, aligned with the reference as the studio does (`subtitles.Align`),
  then each sample cue gets the text of the human cues that overlap it most
  (`subtitles.Analyze`). The estimate says for how many sample cues it has a
  line.
- **Variants:** a model (empty = the step off; translate is required) and a
  reasoning level per step. Variant A starts from Settings as a job resolves
  them. A model field suggests the listed models as you type (any id can
  still be typed); "Batch only" (#44) keeps the suggestions to models with a
  `:batch` variant. `POST /api/items/{key}/lab/estimate` (no AI request) answers the
  sample (`from`, `to`, `total`), `human_lines` and each variant's estimate;
  the body: `{"lang", "reference", "from", "to", "whole", "human",
  "new_bible", "mode", "variants": [{"name", "steps": {"translate": {"model",
  "reasoning"}, …}}]}`.
- **Run** (`POST /api/items/{key}/lab/runs`, after a confirmation with the
  estimated total): one job per variant, of kind `subtitle_lab`. A lab job runs
  the pipeline with the variant's steps instead of Settings; it makes no
  draft, doesn't fill or read the translation cache, and doesn't store its
  bible (it can read a stored one). It is listed on the Jobs page and counts
  for the estimate's calibration (its tokens are real). A run is a row of
  `ai_lab_runs` (the sample's source texts, the human texts, the variants with
  their job and estimate).
- **Comparison** (`/settings/lab/{id}`, `GET /api/lab/runs/{id}`, polled while
  a variant runs), per variant: state and duration; estimate vs real cost,
  also per step; input tokens with the share served from the cache, output and
  reasoning tokens; retries and chunks retried because they shifted; the Go
  checks' flags after translate and at the end; corrections, grouped by
  reason; **chrF** against the human subtitle (character n-grams of 1 to 6,
  β = 2, spaces and tags left out, F per order averaged as in sacreBLEU 2,
  over the sample cues with a human line, once the job is ready), the best one
  starred. Then every sample cue: source, each variant, the human line, with
  "only cues that differ". chrF is a guide: several good translations exist.
- **Use in Settings** writes a variant's model and reasoning of each step
  (off as `off`, the model's own reasoning as `default`) after a confirmation.
- **Past runs** (`GET /api/lab/runs`): item, sample, each variant's state, cost.

### AI assist (#67)

Optional, through OpenRouter (§4). Every call follows a click: **nothing is
sent during scans**. Requests are throttled (4 per second) and 429/5xx are
retried with backoff.

- **Models per case**, each a setting picked from a dropdown in Settings → AI
  assist:

  | Case | Setting / env var | Default |
  |---|---|---|
  | Translation of TMDB's text | `ai_model_translate` / `METADATARR_AI_MODEL_TRANSLATE` | `google/gemini-3.1-flash-lite` |
  | Description from a web search | `ai_model_web` / `METADATARR_AI_MODEL_WEB` | `openai/gpt-4.1-mini` |
  | Draft from the metadata only | `ai_model_draft` / `METADATARR_AI_MODEL_DRAFT` | empty = same as translation |
  | Logos (upscale, translate, from the poster) | `ai_model_logo` / `METADATARR_AI_MODEL_LOGO` | `google/gemini-2.5-flash-image`; `off` disables it |
  | Subtitle translation and match check (#20) | `ai_model_subtitle` / `METADATARR_AI_MODEL_SUBTITLE` | empty = same as translation |
  | Subtitle translation steps (#40): prepare, translate, review, escalate | `ai_model_subtitle_<step>` / `METADATARR_AI_MODEL_SUBTITLE_<STEP>` | empty = same as the subtitle model; `off` skips the step |
  | Reasoning effort of each step | `ai_reasoning_subtitle_<step>` / `METADATARR_AI_REASONING_SUBTITLE_<STEP>` | `default` (the model's), `none`, `low`, `medium`, `high`; prepare `low`, translate `none`, review `none`, escalate `none` (#184) |
  | Saver mix (#90, as the iOS app) | `ai_subtitle_mix` / `METADATARR_AI_SUBTITLE_MIX` | `saver`: a step whose model is empty uses `anthropic/claude-sonnet-5.5` (prepare, review, escalate) or `anthropic/claude-haiku-5.5` (translate), and the subtitle model once that one leaves the model list; `custom`: the subtitle model |
  | Review scope (#90, #181) | `ai_subtitle_review_scope` / `METADATARR_AI_SUBTITLE_REVIEW_SCOPE` | `doubtful` (default): the doubtful cues only, errors fixed, no rewording; `flagged`: the cues the checks flagged and 1 in 20; `all`: every cue |
  | Batch API by default (#102) | `ai_subtitle_batch` / `METADATARR_AI_SUBTITLE_BATCH` | `on`: a translation runs through OpenRouter's Batch API; `off`: at once. Since #180 only seeds the Balanced preset, whose own Batch API choice then decides |

  **AI translation presets** (#180, storyboard page 14) replace these step
  settings in the UI: a preset is a name, the model (or off) and reasoning of
  each step, what the review reads (nothing = review off, `doubtful`, `flagged`,
  `all`), escalate on or off, and the Batch API (table `ai_presets`). One is the
  default. On first use three are made: **Low cost** (DeepSeek V4.1 Flash
  prepares and translates, reasoning none, no review, no escalate), **Balanced**
  (the default: the steps the settings above gave, so nothing changes) and
  **Best quality** (Claude Sonnet 5.5 every step, reasoning medium/low/medium/medium,
  every line reviewed, escalate). Settings → AI links to `/settings/presets`:
  the presets as cards (cost of a 600-line episode, calibrated, batch or at once;
  models; review; who uses it), New, Edit, Duplicate, Make default, Delete (not
  the default; its shows go back to the default), and the shows and films with a
  preset of their own. A show or a film is given a preset on its item page or
  there (`ai_item_presets`); its seasons and episodes use the show's; any other
  item uses the default. The AI translation plan groups its items by show or
  film with their preset and cost, and a group's preset can be changed for that
  job only. A job keeps the preset's name (`ai_jobs.preset`) and its steps as
  they were at Start (a retry uses them); its page shows a chip per row that
  opens those values. A model a preset names that OpenRouter no longer lists is
  replaced as for the settings. The AI checks score that lets a translation go
  to Plex (`subtitle_ai_checks_min`) stays one setting for every preset. Routes:
  `GET/POST /api/ai/presets`, `PUT/DELETE /api/ai/presets/{id}`,
  `GET/PUT /api/items/{key}/ai-preset` (`{"preset_id": 0}` = the default);
  `GET/POST /api/items/{key}/subtitles/translate` take `preset` for the plan's choice
  and answer the preset used.

  Settings → AI keeps the Find subtitles AI checks score, a link to the
  translation lab, and the models OpenRouter no longer lists with the one used
  instead (`GET /api/ai/status` `replaced`).

  The dropdowns list the endpoint's models (`GET {base}/models`, cached in
  SQLite for 24 h, "Refresh list" reloads it) that fit the case: text cases
  need `text` and not `image` in `architecture.output_modalities` (a model
  without modalities counts as text); the logo model needs `image` in both
  `input_modalities` and `output_modalities`. They are searchable and show each model's
  price. A "Batch only" checkbox (#44, shown when some listed model has a
  `:batch` variant) keeps only the models that can run through the Batch API. A saved model that is no longer listed stays selected with a
  warning, and calls use a **fallback** instead (#81): the case's default
  (translation, web, logo) when the cached list has it, else, for a case
  without a default of its own, the model it inherits (a subtitle step: the
  subtitle model, then the translation model). Only the cached list is read
  (no request); without one nothing is replaced. The server logs the
  replacement once and `GET /api/ai/status` returns it as
  `"replaced": {case: saved model}`. An env var makes the dropdown read-only. Without a model list
  (a gateway without `/models`), the dropdown is a text input.
  `GET /api/ai/models?case=translate|web|draft|logo|subtitle|subtitle_<step>[&refresh=1]` →
  `{"models": [{id, name, context_length, pricing, architecture, batch}], "fetched_at"}`
  (`batch`: the price of the model's `:batch` variant, which the list doesn't show apart)
  (`"models": null` without a list).
- **Web search:** `ai_web_search` (`on`/`off`, default on) and
  `ai_web_max_results` (1-10, default 5). OpenRouter's web plugin is used
  (`"plugins": [{"id": "web", "max_results": N}]`); it is billed per request.
- **Text drafts** (item page, edit dialog): "✨ Draft with AI" under the title,
  summary and tagline inputs. `POST /api/items/{key}/ai/text`
  `{"field": "summary|tagline|title", "web": false, "regenerate": true}`
  (`web` can only turn web search off for one request). The draft is made, in
  this order of preference:
  1. **translation** of TMDB's text of that field in another language (TMDB's
     original language first, then English, then by language code), with the
     translation model;
  2. otherwise, with web search on, a **web** search: the prompt identifies the
     item by title, year, type and its IMDb/TMDB/TVDB IDs; the model writes the
     text in its own words (no verbatim copy) and answers `NOT_FOUND` when the
     results don't clearly match the item;
  3. otherwise a **metadata**-only draft (title, year, genres), labelled low
     confidence; the model answers `NOT_FOUND` when it doesn't know the work.

  The answer: `{"field", "lang", "text", "not_found", "basis":
  "translation|web|metadata", "source_lang", "model", "citations": [{"title",
  "url"}], "unverified", "cost", "cached", "created_at"}`. Citations are
  OpenRouter's `url_citation` annotations (http/https only, deduplicated); a
  web draft without any is `unverified`. `cost` is OpenRouter's reported cost
  in USD (`usage.include`).
- The draft **only fills the edit input**: the UI shows its basis, model,
  cost and sources, with "Regenerate", "without web search" and "undo". It
  reaches Plex only through "Save to Plex" (`PATCH /api/items/{key}`).
- **Cache:** drafts are stored per item, field, target language and basis
  (`ai_drafts`), so asking again doesn't pay twice; "Regenerate" makes a new
  call with the model currently set.
- **What is sent:** the item's type, title, original title, year, genres,
  IMDb/TMDB/TVDB IDs, season number and show title, TMDB's original language
  and TMDB's text in other languages. Never a token, a Plex URL or a file path.
- **AI logos** (item page, logo dialog). Every logo is made from a **reference
  image**, in one of three modes:

  | Mode | Reference | Result | Offered |
  |---|---|---|---|
  | `upscale` | a low-resolution logo | the same logo, larger | "✨ Upscale" on the selected Plex, TMDB or fanart.tv logo when it is below the `logo_resolution` minimum (800 px wide when the item has no Plex logo to measure) |
  | `translate` | a logo in another language | the same style (typeface, colours, effects, layout) with the logo text | "✨ Make a {lang} version" on the selected TMDB / fanart.tv logo in another language than the library's (not on the Plex logo: its language is unknown) |
  | `poster` | the Plex poster, else the first TMDB poster | a title logo in the poster's style (its title lettering if it shows one, else its typefaces, colours and mood), text only | "✨ Create from the poster" in the logo dialog's ✨ AI tab, when the item has a poster |

  The **logo text** (translate, poster) is an editable field in the ✨ AI tab, prefilled with the title in the library's language (TMDB's
  translation, else the Plex title), 1 to 80 characters; the prompt asks for it
  letter for letter and the UI shows it with "check the spelling".
  `POST /api/items/{key}/ai/logo` `{"mode": "upscale|translate|poster",
  "source": "plex|tmdb|fanart", "file_path": "...", "url": "...", "text": "..."}`
  (mode `upscale` and source `plex` by default; `text` defaults to the title
  above). References are only the item's own images: its Plex logo (through
  the photo transcoder as PNG at its measured size) or poster (JPEG, 780 px),
  or its cached TMDB / fanart.tv logos and TMDB posters, never an arbitrary
  URL. A TMDB poster is not accepted as a logo reference, or the reverse.
  1. Image models rarely return transparency, so the model is asked for the
     logo on a flat **key colour** absent from the reference (pure green,
     magenta or blue: the one with the fewest reference pixels near it). A
     reference logo is composited on that colour; a poster is sent as is. The
     prompt depends on the mode: redraw identically (same words, letterforms,
     colours, layout; nothing added); same style with the new text; or a
     title logo in the poster's style without any picture. The request asks
     for image output (`"modalities": ["image", "text"]`) and an aspect ratio
     (`"image_config": {"aspect_ratio": "21:9"}`): the reference logo's, or
     16:9 / 21:9 by text length for a poster logo.
  2. The image is read from `message.images`, from image parts of the
     content, or from a data URL written in the text. When the answer has no
     image (image models sometimes answer with a scrap of text), the request
     is made **once more**; a text-only answer costs next to nothing. A
     refusal (a `refusal`, or a finish reason such as Gemini's `IMAGE_SAFETY`)
     is not retried. The error then names the finish reason. The costs of
     both requests are added up.
     The returned image (a data URL) gets its background removed. The
     background is what a **flood fill** reaches from the border: seeds are
     border pixels close to the border's median colour or a corner's colour
     (at least 60 % of the border), and the fill moves through small colour
     steps that stay close to their seed, so a gradient, a vignette or
     padding bars of another flat colour (when the model extends its canvas)
     are removed too (#73). Other pixels (holes of letters, edges) are keyed
     against the background's median: a saturated background by how much
     each pixel leans towards it (soft edges get partial alpha and the key's
     share of their colour is removed, so no coloured fringe); any other one
     by colour distance. An image that already has a transparent border is
     kept as is. The result is cropped to the logo with a small margin.
  3. Models often draw the logo smaller than asked within their canvas: when
     the cropped logo is under the `logo_resolution` minimum, it is
     **enlarged** to it (bicubic, on premultiplied alpha so edges stay clean),
     up to 3×; the factor is stored and shown ("enlarged ×2.1"). The prompt
     asks for the logo to span the full width with a thin margin (#73).
     It is **rejected** (HTTP 422, with the reason, and a small `preview` of
     what the model returned when it returned an image) when the model returned no
     image, the background can't be removed, or it would need more than 3× to reach
     the minimum; in `upscale` mode also when the proportions moved by more than
     30 % or it is not larger than the source; in the other modes when it is
     taller than wide.
  4. It is stored as a PNG in SQLite (`ai_logos`, the 6 newest per item) and
     listed under the TMDB and fanart.tv logos with an "✨ AI-generated" badge,
     its size, how it was made (mode, reference, text), model and cost, with
     "Use in Plex" and "Delete".
  5. **Cost:** one image per click. With Gemini 2.5 Flash Image, Google's
     price is about $0.04 per generated image (output images are billed as
     1,290 tokens at $30 per million); the reference image and prompt add a
     fraction of a cent. The cost OpenRouter reports is shown under each logo.
     `GET /api/items/{key}/ai/logos`, `GET|DELETE /api/items/{key}/ai/logos/{id}`.

- **Reading PGS text** (#104, storyboard 02a–02c): `GET
  /api/items/{key}/subtitles/pgs/{stream}` answers the track's state (`none`,
  `reading` with its progress, `ready` with its lines and how many the model
  wasn't sure of, `failed`) and, before reading, the estimate (captions =
  the track's timed captions, each picture 1,120 prompt tokens (Gemini 3's
  default image resolution, whatever the picture's size; about 200 for
  Claude, the Gemini count for other models) and 20 answer tokens, plus the
  prompt of each request, at the model's listed price; about $0.31 a
  1,000-caption film with Gemini 3.1 Flash-Lite. Once the model has read a
  track, the estimate is instead the real cost per caption of its latest 5
  reads (`calibrated`: how many), #106). `POST` (the user's click, which shows the cost) reads it in
  the background; `{"again": true}` reads a track again. `GET
  …/pictures/{n}` serves a caption's picture and `PATCH …/lines/{n}`
  `{"text"}` fixes a line. The studio shows the offer under the reference
  picker when the reference is a PGS track and AI is set up; the text page
  lists the unsure lines first, each next to its picture. The translation
  estimate of an item whose reference is PGS answers `409` with
  `pgs: {stream, estimate}`; the plan sheet then offers to read it first
  and its Start sends `read_images: true`, which reads the text, then starts
  the translation job.

## 9. Scanning

- **Manual:** a "Scan now" button for each library and a "Scan all" button.
- **What is read:**
  - Movie and show libraries only (`/library/sections`); each library's
    configured language is kept.
  - Items are listed page by page (`/all`, 200 per page). Each item's full
    record (`/library/metadata/{key}`) is then fetched, 4 at a time. The full
    record is the only place with the artwork types (`Image`), the GUIDs and the
    audio and subtitle streams.
  - Shows: their seasons (`/children`), and each season's episodes
    (`/library/metadata/{season}/children`) with each episode's full record
    (one request per episode: the listing has no streams). Stored per
    episode: title, summary, thumbnail, air date, season and episode number,
    and audio and subtitle streams. Episode images are not measured. This
    makes a TV library scan cost about one request per episode.
  - Movies, shows and collections **without a logo**: the logos Plex offers
    (`/clearLogos`, read-only, #51), stored as `plex_logos`. Fetching them
    during the scan, rather than on demand, lets the missing-logo view sort
    them into buckets without asking Plex once per listed item; it costs one
    request per item missing a logo. An error (e.g. an old server without the
    route) stores an empty list and does not fail the scan. Applying any logo
    re-reads the item, so the list empties once it has one.
  - Collections are scanned for each library.
- **Stored:**
  - Artwork as the list of Plex image types present (e.g. `coverPoster`,
    `background`, `clearLogo`), plus the `thumb` and `art` paths.
  - Audio and subtitle languages as their BCP 47 tag (`fr`), or the ISO 639-2
    code (`fra`) when Plex has no tag.
  - The size of the poster, background and logo (`image_sizes`), read from
    the image header only (JPEG, PNG, GIF, WebP) with a request to the Plex
    image path (never to an absolute URL, so the token stays on the server).
    The size is cached with the image's path, which changes when the image
    does, so a rescan measures only new or changed images. An image that
    can't be measured is skipped (its check is n/a) and retried next scan.
    Applying artwork re-reads the item and measures the new image.
- **Rescans** update rows in place. Items and libraries that disappeared from
  Plex are deleted, but only once the scan has completed successfully, so a
  failed scan never wipes data.
- **Jobs:** one scan at a time, run in the background. Progress (items done /
  total) is saved to SQLite every second. A scan interrupted by a restart is
  marked `failed`.
- **Plex webhooks** (#9): incremental rescans without a full scan.
  - **Endpoint:** `POST /api/webhooks/plex/{secret}`, public (Plex cannot sign
    in) and authenticated by the secret in the URL: 128 random bits, created on
    first use, compared in constant time, stored in SQLite (`webhook_config`).
    The settings page shows the full URL to paste into Plex (Settings →
    Webhooks), the last event received, and replaces the secret on demand
    (`POST /api/webhooks/plex/rotate`; the old URL stops working). Reading
    the URL (`GET /api/webhooks/plex`) needs a session.
  - **Payload:** Plex's `multipart/form-data`, read as a stream: the JSON
    `payload` field (≤ 1 MB) is parsed, the attached thumbnail is discarded
    (never written to disk). Body ≤ 16 MB.
  - **Rate limits:** requests with the right secret, 10/s with bursts of 100;
    with a wrong secret, a separate bucket of 1/s (bursts of 10), so guesses
    can't block Plex. Over the limit: `429`.
  - **Events:** only `library.new` changes what Metadatarr audits. It names
    the top-level item to rescan: a movie or show itself, a season's show, an
    episode's show. Other events (playback, rating, admin) and other library
    types are acknowledged (`200`, `"ignored"`), as are events from a Plex
    server other than the selected one.
  - **Debounce:** an item is rescanned once no new event came for 30 s, and
    at most 5 min after the first one (Plex sends one `library.new` per episode
    of a season pack: they make one rescan of the show). At most 1,000 items
    wait at once (beyond that: `503`, run a full scan). The queue is in memory:
    a restart loses it.
  - **Incremental rescan:** one item at a time, never during a full scan
    (queued items wait for it to end, and a full scan waits for a running item
    rescan). The item and a show's seasons and episodes are read and measured like in a
    full scan and saved under the library's last completed scan, then linked
    to TMDB, looked up on fanart.tv (errors are logged, not fatal) and their
    checks recomputed. A library that was never scanned is skipped.
  - **Limits:** requires Plex Pass and a network path from Plex to
    Metadatarr. Plex doesn't send a webhook when someone edits artwork or text
    by hand, and none when an item is removed, so manual scans are still
    needed for those changes.

## 10. Architecture

```
┌──────────────── Docker (scratch) ────────────────┐
│  metadatarr (single static Go binary)            │
│   ├─ HTTP API  /api/...                          │
│   ├─ Embedded SvelteKit SPA (static, go:embed)   │
│   ├─ Scanner (Plex, TMDB, fanart.tv clients)     │
│   ├─ AI jobs, subtitle batch (background)        │
│   └─ SQLite (/config/metadatarr.db)              │
└──────────────────────────────────────────────────┘
        │                       │
   Plex Media Server        api.themoviedb.org
   (+ plex.tv auth;         webservice.fanart.tv (optional)
    webhooks in, optional)  openrouter.ai (optional, on click)
                            api.opensubtitles.com (optional, on click)
```

- Backend: **Go** (stdlib `net/http`, no heavy framework).
- Frontend: **SvelteKit** (`adapter-static`) + **Tailwind CSS**, built at image
  build time and embedded into the binary.
- Cross-compiled for each architecture (`GOOS/GOARCH/GOARM`); the image build
  needs no QEMU.

## 11. Engineering process

- **Every change starts from a GitHub issue.** See `CLAUDE.md`.
- **Spec-driven development (#132).** Features go through GitHub Spec Kit
  (`/speckit-specify`, `/speckit-plan`, `/speckit-tasks`, `/speckit-implement`)
  under the constitution in `.specify/memory/constitution.md`. Each feature has a
  folder `specs/<issue>-<slug>/`; its decisions are folded into this spec before
  merging. A change to the UI is approved as a storyboard (mockups or screens)
  by the maintainer before it is implemented.
- **Conventional Commits** (the PR title is linted), squash-merge into `main`.
- **Semantic versioning** with **semantic-release**: each merge to `main` that
  contains `feat`/`fix`/breaking changes cuts a release (`vX.Y.Z`), publishes
  the GitHub Release notes, and pushes the multi-arch image to GHCR.
- **In-app release notes ("What's new").** The release workflow saves the
  GitHub Release notes (`gh api …/releases`) to
  `internal/releasenotes/releases.jsonl` before the image is built. The file is
  embedded in the binary, so the app never calls GitHub at runtime (local builds
  embed an empty file). `GET /api/release-notes?since=X.Y.Z` (signed-in) returns
  the parsed notes (sections, scoped changes, PR/issue/commit links) newer than
  `since`, up to the running version.
  The header shows the running version next to a GitHub logo that links to the
  release on GitHub. The first time a signed-in user opens a version newer than
  the last one this browser saw (`localStorage`), a modal lists every change
  since that version (only the running release on a first visit). Clicking the
  version reopens it with the full history. `dev` builds never show it.
- CI (lint, tests, frontend check, multi-arch Docker build) must pass before merging,
  and again on `main`: the release workflow runs it on the merged commit and
  releases nothing if it fails.
