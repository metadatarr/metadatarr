# Feature Specification: One gateway per item, one flow per job

**Feature Branch**: `claude/project-thread-7nr2pu` | **Issue**: #157 (parts #158 and later) | **Created**: 2026-12-13 | **Status**: Approved (storyboard page 10: 10.0, 10.1, 10a–10f, 2026-12-13)

## Why

A screen-flow map of the web app (storyboard page 09) showed several ways into
the same work: the subtitle To do list and All tracks list the same rows; a
movie or episode has an item page and a separate subtitle studio page; batches
live in three places (`/bulk`, the Find subtitles run page, the AI translation
jobs). A download and an AI translation were also scored two different ways.
The maintainer's comments on the map: one list with filters, the item page as
the only gateway at movie or episode level, 4 kinds of job each with its own
steps, an action on one item being a batch of 1, and one score formula.

## User Scenarios

### US1: One score formula (P1, #158)

A finished AI translation gets the AI checks score of a download: the mean of
its sync against the reference and the AI match check's confidence (spec §8
"AI checks score"). It is stored on the draft, shown on the job page and
decides `auto_write` (≥ `subtitle_ai_checks_min`). A failed check leaves the
file for review.

### US2: One subtitle list with filters (P1, storyboard 10a)

`/subtitles` lists every movie and episode in the library language, with filter
chips and counts (All, Needs attention, No subtitle, Out of sync, Not measured,
In progress, Waiting for review, In sync, Skipped), a library filter and a
search. A show opens its episodes in place. A row opens its item page on the
Subtitles tab. The selection bar starts a job (Find subtitles, ✦ Translate with
AI, ✦ Check with AI) or deletes external subtitles (dialog). `/subtitles/all`
redirects to `/subtitles`.

### US3: The item page is the one gateway (P1, storyboard 10b)

At movie or episode level the item page has tabs Overview · Artwork & text ·
Subtitles · Checks. The Subtitles tab holds today's item studio (actions,
tracks and drafts as tabs, editor and sync view, dialogs) and the PGS text read
by AI. `/items/{key}/subtitles/{lang}[/pgs/{stream}]` redirects to
`/items/{key}?tab=subtitles&lang={lang}` (with `draft`). Show and season pages
keep their lists.

### US4: 4 kinds of job, each with its steps (P1, storyboard 10.1, 10c–10e)

Every batch is a job of one kind, started from a plan sheet that lists the
kind's steps (Start = confirmation); from an item page it is a job of 1 item.

| Kind | Steps |
| --- | --- |
| Metadata batch | Prepare (reads only) · Your review (tick rows) · Write to Plex · Done |
| ✦ AI translation | Plan · Read PGS text (if any) · Translate · ✦ AI checks · 85+ to Plex, rest to Review |
| Find subtitles | Search (Plex, OpenSubtitles) · Download & re-time · ✦ Check & fix · 85+ to Plex, rest to Review |
| ✦ AI check | Measure sync · ✦ AI reads the lines · Final score (no write) |

`/jobs` lists one row per job with a kind filter; `/jobs/{id}` shows the
kind's steps for every item. `/bulk` and `/subtitles/batch` become job pages.

### US5: ✦ AI check job (P2, storyboard 10f)

For the selected items' current subtitle in the library language: measure the
sync (free), run the AI match check, store the final score; the list and the
item page show it. Nothing is written to Plex.

## Out of scope

Delete external subtitles stays a direct action with a confirmation. The Review
queue stays the one place where held-back drafts wait.
