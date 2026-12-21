# Feature Specification: Keep the AI translation plan's estimate when the page closes

**Issue**: #222 | **Created**: 2026-12-21 | **Status**: Implemented (storyboard 18a–18e approved 2026-12-21)

## Why

"✦ Translate with AI…" opens the plan sheet, which prices every selected item
from the browser, one request at a time. Each price reads the item's reference
track from Plex: about 2 s per episode for an embedded track read for the first
time (measured on 8 episodes; 0.3–0.5 s once Plex has it), so a 195-episode
show shows "Estimating 33 / 195…" for several minutes. Closing the dialog or
the page throws that work away; the next open starts from 0. A preset change on
a group reads every episode again. Start has the same weakness: the browser
sends one request per item (each reading the track again), so closing the page
part way leaves a half-started job.

## The approach

The plan becomes the first step of the AI translation job ("Plan", already a
box on the job's page), run by the server:

1. Opening the plan creates it on the server, which prices its items in the
   background, 4 at a time. The dialog only shows the progress.
2. What pricing reads from Plex (the reference's cues, per item, language and
   track) is kept in SQLite. Pricing again (another preset, a new plan with the
   same episodes, Start) uses it and does not read Plex again.
3. The plan stays until it is started or discarded: on the Jobs page (step
   "Plan"), on its job page, and from the list's "✦ Translate with AI…" for the
   same selection.
4. Start is one request; the server creates the jobs. "Start when priced" lets
   Start be pressed during pricing, with a cost limit.

## User Scenarios

### US1: Close the page while pricing (P1)

The maintainer selects a 195-episode show and opens "✦ Translate with AI…".
The cost line shows "Pricing 33 / 195 · about $0.52 so far" and a progress
bar, with "You can close this: pricing goes on, the plan waits in Jobs". They
close the page. Later, Jobs shows the plan's row (Plan · 195 / 195 priced ·
Waiting for you · ~$3.05); its page shows the priced plan with Start.

### US2: Reopen the same plan (P1)

Opening "✦ Translate with AI…" on the same selection reopens the plan where it
is (pricing or priced), instantly, with "Priced 12 min ago". A different
selection makes a new plan; its items already priced elsewhere show their
price at once, only the others are read from Plex.

### US3: Change a group's preset (P1)

Picking another preset for a show reprices its episodes in under a second,
from the kept reference reads. No "Estimating 0 / 195…".

### US4: Start and walk away (P2)

During pricing, Start reads "Start when priced · up to $3.83". Pressed, the
plan shows "Starts when priced, if the total stays under $3.83"; the page can
close. When pricing ends under the limit, the server starts the jobs (as Start
does). Over it, the plan waits on Jobs: "Priced $4.10, over your $3.83 limit"
with Start.

### US5: Phone (P2)

At 375 px the plan is a full-height sheet; the same lines and buttons, the
progress bar full width. Jobs shows the plan as a card.

## Requirements

- **FR-001** `POST /api/subtitles/translate/plans` `{"items": [{"rating_key",
  "lang"}]}` creates a plan (id = the job's `batch` id) and returns it at once
  (202). If an open plan holds exactly the same items and language, that plan
  is returned instead (US2).
- **FR-002** The server prices the plan's items in the background, 4 at a time,
  one plan at a time (others wait, in order), with the same rules as
  today's `GET …/subtitles/translate` (preset per show or film, PGS items
  offered for reading, skipped items with their reason). Pricing is free (no
  AI call) and read-only for Plex. A server restart resumes the items not yet priced.
- **FR-003** Reference reads are kept per item, language and reference track
  (new table, migration 0042), and reused by pricing and by Start. A kept read
  is dropped when the item's reference track changes (another stream id after
  a rescan) or after 30 days. The price itself is always worked out again from
  today's model prices and calibration (cheap, no Plex).
- **FR-004** `GET /api/subtitles/translate/plans/{id}` returns the plan:
  state (`pricing`, `priced`, `starting`, `started`, `discarded`), priced
  count, groups (show or film, preset, count, cost), skipped, PGS items, total,
  projected total while pricing (average so far × items), `priced_at`, and the
  "start when priced" limit if set. The dialog and the job page poll it every 2 s
  while pricing.
- **FR-005** `PATCH …/plans/{id}` `{"preset": {"<show or film key>": id}}`
  changes a group's preset for this job and reprices that group at once.
- **FR-006** `POST …/plans/{id}/start` `{"review_all", "read_pgs", "limit"}`:
  with the plan priced, the server creates every job (same body as today's
  `POST …/subtitles/translate`, one `batch`) and answers at once; with
  pricing still running, it records the limit (default shown: projected
  total + 25 %, rounded up to the cent) and starts when priced if the total is
  at or under it, else the plan waits for a new Start. Start stays the
  confirmation of the writes without a review (#119), and says so.
- **FR-007** `DELETE …/plans/{id}` discards an unstarted plan. Unstarted plans
  older than 7 days are discarded on their own.
- **FR-008** Jobs lists each unstarted plan as an ✦ AI translation row: step
  "Plan", progress "120 / 195 priced" or "Priced · 195 episodes", state
  *Running* while pricing, *Waiting for you* once priced (or over its limit),
  cost "~$3.05" (an estimate, in muted text). Its page `/jobs/batch/{id}`
  shows the Plan box active and the plan itself (groups, total, Start,
  Discard). Once started, the row and page are today's job.
- **FR-009** The plan sheet (dialog) reads the plan from the server: a
  progress bar, "Pricing N / M · about $X so far (projected ~$Y)", the
  groups as they are priced, "You can close this: pricing goes on, the plan
  waits in Jobs". "Cancel" becomes "Close" (the plan stays) plus "Discard
  plan" as a text button.
- **FR-010** The other plan modes (Find subtitles, ✦ Check with AI) and the
  item page's single translation are unchanged; a single item's estimate
  (`GET …/subtitles/translate`) stays and uses the kept reads.
- **FR-011** No AI request and no Plex write before Start; secrets and
  subtitle text are never logged.

## Out of scope

- Pricing items in the background before any plan is opened (e.g. after a scan).
- A cost limit on jobs already running.
- Plans for Find subtitles or ✦ AI check (their Start does not wait on pricing).

## Storyboard

Canvas "Metadatarr docker storyboards", page **18 Keep the plan when the page
closes**: 18a plan sheet while pricing, 18b reopened and priced (instant
preset change), 18c Jobs list with plans, 18d the plan's job page (Plan step,
over its limit), 18e phone 375 px. Show names are made up.
