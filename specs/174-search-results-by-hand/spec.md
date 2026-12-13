# Feature: Find subtitles search results, and search by hand (#174)

**Status**: storyboard drawn (canvas page 13, boards 13a–13c), waiting for the maintainer's approval. No UI code before it.

## Why

A Find subtitles row says only "Searching…" until it ends, then one reason
line. When nothing is found (#172: an episode with no ids of its own got other
shows' `S01E06`), the user can't see what the search returned, why each result
was dropped, or search with other words.

## What

- **13a** Each row says what the job is doing on it now (searching; downloading
  result n of 3; AI check) and links to its search results ("Search results (58) · 0 tried").
- **13b** The results open under the row, filterable (all, tried, not tried by
  reason), each with what happened: not tried (names another show / episode /
  film; ranked lower), tried (sync %, re-timed %, rejected by the AI check),
  best (kept, written, waits in Review). Kept with the job until the list is cleared.
  "Try this one" opens the item's Subtitles tab and downloads it into a draft, as today.
- **13c** "Search by hand…" opens the item's Subtitles tab on a "Search by hand"
  box: words (filled with the show's or film's title), season and episode for an
  episode; searched on OpenSubtitles.com only (Plex's search takes no words).
  Results are ranked as usual; names of another show/episode stay listed, last.
  Searching is free; trying one uses one download.

## How (planned)

- `subtitle_batch_items.results` (new migration): JSON list of `{source, id, release,
  outcome, why, score}` written as the item is prepared; `step` for the live line.
- `GET /api/items/{key}/subtitles/candidates?lang=&q=&season=&episode=`: with `q`,
  an OpenSubtitles.com `query` search (season/episode when given).
- UI: job page rows (`routes/subtitles/batch`), SubtitleStudio's find dialog.

## Constitution check

No new Plex write (a manual pick goes through today's draft and save routes).
Search is read-only; a download stays an explicit click. One migration. Storyboard
first (principle III).
