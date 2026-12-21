# Feature Specification: Import a season's subtitle files as the reference

**Issue**: #253 | **Created**: 2026-12-21 | **Status**: Approved by the maintainer 2026-12-21 ("Let's go"), storyboard 20a–20g; built in PR #254 (the preview has no "Check on video" yet: FR-12 is left for a follow-up)

## Why

Some seasons have no usable subtitle in Plex: no embedded text track, no
sidecar, nothing Plex or OpenSubtitles can find. The list shows their episodes
as *No subtitle, no reference*, so neither Find subtitles nor ✦ Translate with
AI can help. Yet the user often has a folder with one subtitle per episode in
another language (an English fan release, an old DVD rip). Today each file has
to be added one episode at a time in the studio, and nothing tells the user
that this makes it the reference for a translation.

This feature takes the whole folder at once, matches each file to its episode,
shows the matches for the user to fix, uploads the confirmed files to Plex in
their language, and hands the episodes to the existing AI translation plan.

## How references work today (what this builds on)

- A **reference** is any readable text track of the item in Plex, external
  (sidecar, downloaded, uploaded) or embedded, in another language than the
  library's. `pickReference` ranks them by `subtitle_reference_langs` (default
  `en`), full before forced, then SDH, external before embedded.
- The studio already accepts a draft in any language (`lang=en`) from an
  uploaded file. Without a reference the draft is kept as is and judged on the
  **film's length** (`subtitles.CheckLength`). Saving uploads it with
  `POST /library/metadata/{key}/subtitles`, title `Show S01E05.en.srt` (Plex
  takes the language from `.en.`), then restores Plex's subtitle selection.
- So an English file uploaded to an episode **is** its reference from then on:
  the sync check, Find subtitles, ✦ Translate with AI and the 85 gate (AI checks
  score, `subtitle_ai_checks_min`) all work with no change.

## User scenarios

1. **One season, English files, nothing in Plex** (the case that started it): a
   folder of 9 `.srt` files named `Show.E01.720p.HDTV.x264-GRP.en.srt` …. The
   user opens the season page, picks "Import subtitle files…", drops the folder,
   sees 9 rows matched by episode number, all English, all fitting the episode
   lengths, confirms, then starts ✦ Translate these 9 into French.
2. **Files named with absolute numbers** (anime): season 2 starts at `13`.
   Metadatarr sees numbers past the season's count and proposes "absolute
   numbering" (13 → S02E01), with the reason on each row.
3. **A messy folder**: one file has no number, two files claim episode 4, one
   episode already has an English track, one file is in Spanish. The preview
   shows each problem on its row; the user fixes or skips them; Upload counts
   only the rows that are ready.
4. **A zip** downloaded from a subtitle site: the same flow, the zip opened on
   the server.

## Requirements

### Entry points

- **FR-1** The show page and each season page get a box "Subtitle files" with
  **Import subtitle files…** (desktop: also a drop zone). On a season page the
  files are matched to that season; on the show page to the whole show.
- **FR-1b** On `/subtitles`, an opened show's episodes are grouped under one line
  per season ("Season 1 · 9 episodes · 9 with no reference"), each with
  **⇪ Import subtitle files…**, which opens the same dialog for that season
  (storyboard 20g). It is a yellow button when the season has episodes with no
  reference or no subtitle, a plain link otherwise; on a phone it wraps under
  the season's name. (Maintainer's request, 2026-12-21.)
- **FR-2** Input is chosen **in the browser**: several files, a folder
  (`webkitdirectory`; sub-folders read, other files ignored) or **one `.zip`**.
  Accepted: `.srt`, `.ass`/`.ssa`, `.vtt` (as the studio), at most 2 MB each,
  at most 200 files and 30 MB in one import. No path on the server is read:
  Metadatarr runs in Docker and the folder is on the user's computer.

### Matching (Go, `internal/subtitles/importmatch.go`, table-driven tests)

- **FR-3** Each file name is cleaned first: extension and a trailing language
  tag (`.en`, `.eng`, `.English`) removed, bracketed release groups and CRCs
  (`[GRP]`, `[1A2B3C4D]`), resolutions (`720p`, `1080i`), codecs (`x264`,
  `HEVC`, `AAC`), years and the show's own title ignored.
- **FR-4** Patterns, strongest first; each row keeps the one that matched as
  its **reason**:
  1. `S01E02`, `s1e2`, `S01.E02`, `S01E02E03` / `S01E02-E03` (first episode,
     flagged "two episodes in one file");
  2. `1x02`;
  3. `Season 1 Episode 2`, `Episode 2`, `Ep 02`, `E02`, `#02`, `第2話`;
  4. a **bare number** (`- 02`, ` 02 `, `_02`): when several numbers are in a
     name, the one whose value **changes from file to file** is the episode
     (the others, like a season `1` or a `2005`, stay the same across the set).
- **FR-5** **Numbering**: on a season page a bare number is the episode in that
  season. When the numbers of the set don't fit the season (a number past its
  count) but fit once shifted by the episodes of the seasons before it,
  **absolute numbering** is proposed (`13` → S02E01, from Plex's episode order;
  Plex's `absoluteIndex` is used when the agent provides it). A choice at the
  top of the preview switches between *Episode number*, *Absolute number* and
  *Order of the files*; on the show page bare numbers default to absolute.
- **FR-6** **Order of the files** (natural sort: `2` before `10`) is offered
  when nothing else matches, and only applies on its own when the number of
  files equals the number of episodes; its rows are amber ("matched by order").
- **FR-7** Every row's episode is a select the user can change; Skip is one of
  its choices. Two files on one episode is a **conflict** (red); Upload is
  disabled while a conflict remains.

### Language

- **FR-8** The language of each file comes from its name tag when there is one,
  and from its **text** otherwise and as a check: a small Go detector counting
  common words (stop-word lists for the languages Metadatarr knows names for;
  no new dependency). Name and text disagreeing is amber. One select at the top
  sets the language of every row ("English · detected in 9 of 9"); a row can
  differ. A file in the library's own language is offered as a subtitle (not a
  reference) and keeps the studio's usual sync/length rules.
- **FR-9** A file whose text is mostly images or music signs (`♪`) or has fewer
  than 20 cues is flagged ("too short for a reference").

### Checks before upload (free)

- **FR-10** **Length fit**: `CheckLength` against the episode's duration from
  Plex (last line within a minute after the end and past 70 %). Shown per row as
  "ends 44:10 of 46:02". A failed fit is amber and the row stays checked only if
  the user ticks it again.
- **FR-11** **Sync against another track**: when the episode already has a
  readable text track in any language, the file is scored against it
  (`subtitles.Analyze` after the usual alignment); a fixed offset found by the
  alignment is applied to the file before upload and shown ("+1.2 s").
- **FR-12** **Check on video**: each row has ▶ Check on video (the existing clip
  dialog, #147), the file's lines over 30 s of the episode, for a spot check.

### Episodes that already have a track in that language

- **FR-13** Default **Skip** ("has English already: Embedded · SRT"). Other
  choices on the row: **Add alongside** (both tracks stay; the imported one is
  then the preferred reference of that episode, kept in a new table
  `subtitle_reference_prefs` (rating key, language → stream id), read by
  `pickReference` before its ranking), and, for an external track only,
  **Replace** (the old external track deleted after the upload, as the existing
  delete route does; an embedded track can't be replaced).

### Upload

- **FR-14** Nothing is sent to Plex before **Upload N subtitles to Plex**, whose
  label says how many, in which language, and that Plex's subtitle selection
  stays as it is. That click is the confirmation (spec §8 "Editing in Plex").
- **FR-15** The import runs as a background job of the existing jobs list (kind
  "Import subtitles", one row per episode): each file becomes a draft
  (`source: "import"`, the file name kept), uploaded through `uploadDraft`
  (title `Show S01E05.en.srt`, selection restored), one episode at a time.
  The track's origin reads "Imported by you · ‹file name›". A failure stays on
  its row with the reason and a Retry.
- **FR-16** **Done screen**: uploaded / skipped / failed counts, and
  **✦ Translate these N into French…**, which opens the existing translate plan
  (#119, #222) for those episodes with the imported track as the reference and
  the plan's usual auto-write at 85. No AI call or cost before that plan's Start.

### Server side

- **FR-17** Routes (behind `requireSession`):
  - `POST /api/items/{key}/subtitles/import` (multipart files or one zip) →
    `201 {"import": id, "rows": [...], "numbering", "language"}`: files parsed,
    matched, checked; kept in SQLite (`subtitle_imports`, the files' cues as
    JSON, dropped after 24 h or once uploaded). Read-only for Plex.
  - `PUT /api/subtitle-imports/{id}` (numbering, language, rows' episode,
    action) → the rows re-matched and re-checked.
  - `POST /api/subtitle-imports/{id}/upload` → `202 {"job"}`.
  - `GET /api/subtitle-imports/{id}` (the preview, or the job's rows).
- **FR-18** Migration `NNNN_subtitle_imports.sql`: `subtitle_imports` and
  `subtitle_reference_prefs`.

## Out of scope

- Reading a folder on the server (mounted path): not always mounted, a second
  way in to maintain; the browser picker covers it.
- Writing sidecar files next to the videos: needs write access to the media,
  outside the Plex API; uploading to Plex keeps the rule that Metadatarr writes
  to Plex only through its API, on a click.
- Checking the timing against the audio (decision card, see Decisions).
- Movies: a movie has one file; the studio's Upload already covers it.

## Decisions

- **Decided by the maintainer (2026-12-21)**: the imported files are uploaded to
  Plex as the episodes' own tracks in their language (not kept in Metadatarr only).
- **Decided by the maintainer (2026-12-21)**: free checks only (length fit, sync
  against another text track, Check on video); no paid timing check against the
  audio in this feature.

## Success criteria

- A season of 9 English files named by episode number imports in two clicks
  after the drop, and the translate plan opens with 9 episodes and a reference.
- Every name pattern of FR-4 and both numberings of FR-5 have a passing test
  case; a set with a conflict or an unmatched file cannot be uploaded without
  the user's fix or skip.
- No request writes to Plex before Upload; scans and the preview stay read-only.
