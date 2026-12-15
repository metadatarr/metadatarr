# Feature Specification: Ignore a show or a movie for subtitles

**Issue**: #195 | **Created**: 2026-12-15 | **Status**: Approved (storyboard 15a–15d, 2026-12-15)

## Why

Some shows and movies need no subtitle at all, for example an anime whose
audio is already in the library language. Each of their episodes sits under
"Needs attention" in the Subtitles list (one 88-episode show can be the whole
filter), counts against the in-sync bar and can be picked by Find subtitles
and the AI jobs. The setting `subtitle_skip_audio` (#145) skips every video
with audio in the library language, which is too broad when only some shows
should be left alone, and is off by default.

## User Scenarios

### US1: Ignore a show from the list (P1)

On the Subtitles list the user ticks a show (or several shows and movies) and
picks **Ignore…** in the selection bar. A small dialog says what happens
("88 episodes leave Needs attention; new episodes are ignored too; nothing is
written to Plex") and its **Ignore** button confirms. The rows leave the
current filter and a toast offers **Undo**.

### US2: Ignore or stop ignoring from the item page (P1)

A show's or a movie's page, Subtitles tab, has a "Subtitles for this show"
box: **Ignore this show** when it is needed, or the **Ignored** badge with
**Stop ignoring** once ignored. An episode or season page of an ignored show
says so and links to the show; it has no button of its own.

### US3: See and undo what is ignored (P2)

The list's filter menu has **Ignored (N)**, which replaces the former
*Skipped* filter. It holds the rows the user ignored (badge **Ignored**) and
the rows skipped by the audio setting (badge **Ignored · French audio**, the
library language's name). Ticking ignored rows turns the selection bar into
**Stop ignoring** (only for the ones the user ignored; the audio setting is
undone in Settings).

## Requirements

- FR-001: An ignore applies to a **show** or a **movie** (its Plex rating key)
  and is stored in Metadatarr's database only (new table, migration). Seasons
  and episodes have no ignore of their own: an episode is ignored when its
  show is, including episodes added to Plex later.
- FR-002: An ignored row gets the state `ignored`, whatever its subtitle
  state would be (in sync included), except work in flight: a running AI job
  or a draft waiting for review keeps its state until it ends.
- FR-003: `ignored` rows are out of *Needs attention* and every other filter
  but *Ignored* and *All*; out of the filter counts and the in-sync bar (the
  page reads "2,083 items · 88 ignored"); not picked by Find subtitles, AI
  translation, the AI check job or Re-check; not read by the background sync
  measure.
- FR-004: The state `skipped_audio` (#145) is shown as "Ignored · <language>
  audio" in the same *Ignored* filter; the setting and its rule do not change.
  A row both ignored by the user and skipped by audio shows "Ignored".
- FR-005: Ignoring cancels nothing: running jobs finish; their drafts can
  still be reviewed. Existing subtitles in Plex are not touched. No Plex write.
- FR-006: API: `PUT /api/items/{key}/ignore` and `DELETE /api/items/{key}/ignore`
  (show or movie keys only, 400 otherwise), and `POST /api/subtitles/ignore`
  `{"keys": [...], "ignore": true|false}` for the selection bar. Protected by
  the session like every route; the read-only API token cannot call them.
- FR-007: `GET /api/items/{key}/ignore` answers `{"ignored", "ignored_at",
  "by_show", "owner"}`: a season or an episode answers for its show
  (`by_show: true`). Overview rows carry `ignored_at`.

## Out of scope

- Ignoring a single season or episode.
- Missing logos and other checks: the ignore is for subtitles only.
- A reason or note per ignore.

## Clarifications

- 2026-12-15: Vincent asked for "an ignore show button with a dedicated
  status" (example: an anime already in French, no subtitle needed). Open
  points settled by the storyboard: the name (Ignore / Ignored), the filter
  shared with the audio setting, where the buttons live.
- 2026-12-15: storyboard page 15 (15a–15d) approved by Vincent ("I approve").
