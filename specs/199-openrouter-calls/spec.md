# Feature Specification: The state of a job's OpenRouter calls

**Issue**: #199 | **Created**: 2026-12-15 | **Status**: Approved (storyboard 16a–16e, 2026-12-15)

## Why

While an ✦ AI translation job runs, its page says "Translate 0 of 188" and
nothing else. The user cannot tell what Metadatarr is waiting for: how many
OpenRouter requests are queued, out, answered or failed, which OpenRouter
batches are open, at which provider, since when, and when they were last
checked. A batch can sit "in progress" at a slow provider for an hour with
nothing on screen to tell a stuck job from a normal one.

Example (a real 188-item job, 12 minutes after Start): 21 prepare requests
(season bibles) answered directly in 1 min 24 s, then 1,624 translate requests
in two OpenRouter batches at one provider, both "in progress", 0 answered.

## User Scenarios

### US1: See where a running job's requests are (P1)

On a job page (several items, or one item) an **OpenRouter calls** panel sits
under the steps. It shows: started at, elapsed, last answer at; five counts
(waiting, sending now, in a batch, answered, failed) and a bar; one row per
step (prepare, translate, review, escalate) with model, how it is sent (direct
or Batch API), the counts and the time; one row per OpenRouter batch with
provider, answered of total, sent at, age, last checked by Metadatarr, expiry.
A one-item job run "at once" lists the requests in flight with their age, and
why a retry happened.

### US2: Know when a provider is slow (P1)

When a batch has had no new answer for 30 minutes, the panel shows an amber
warning naming the provider, how long it has waited, and when the batch
expires (what happens then: its requests are retried once). The running step's
box says "waiting on <provider>".

### US3: See it from the Jobs list (P2)

Each AI job row of the Jobs list has one line: where its OpenRouter requests
are (running), the warning (slow), or totals and duration (finished).

### US4: A finished job (P3)

Once the job ends, the panel keeps the totals and each step's duration;
batches fold into one line.

## Requirements

- FR-001: The panel reads only Metadatarr's database and the worker's memory.
  No new OpenRouter call: the worker keeps polling each open batch once a
  minute (`GET /batches/{id}`), as today.
- FR-002: `ai_batches` gains `checked_at`, `expires_at`, `done_requests` and
  `failed_requests` (new migration), filled from that same poll
  (`request_counts`, `expires_at`).
- FR-003: "Sending now" = direct requests the worker has sent and not yet got
  back, held in memory (they stay `pending` in the database, so a restart
  resends them as today). "Waiting" = pending and not in flight; "in a batch"
  = submitted; answered = done; failed = failed attempts (a retry is a new
  request).
- FR-004: API: `GET /api/jobs/{id}` adds `"calls"` (one job) and
  `GET /api/jobs/batch/{batch}` answers the jobs one plan started with their
  `"calls"`: the totals, the per-step rows, the batches and the requests in
  flight, with the server's time. Protected by the session; the read-only API
  token can call them (GET).
- FR-005: The job pages refresh the panel every 5 s while the job runs (as
  they refresh today), and stop when it ends. The group page loads its jobs
  from a group route instead of the whole Jobs list, which also asks
  OpenRouter for the balance on each call.
- FR-006: Slow provider: a batch not final whose last new answer (or
  submission) is 30 minutes old or more. Shown on the panel, the step box and
  the Jobs list line.
- FR-007: `GET /api/jobs` carries a short `calls` summary per AI job for the
  Jobs list line, from the same tables (no OpenRouter call per job).
- FR-008: Nothing is written to Plex; no setting is added.

## Out of scope

- Moving a slow batch's requests to direct calls (a later issue if wanted).
- Server-sent events; the 5 s refresh stays.
- Other jobs (Find subtitles, metadata batch): they make no OpenRouter call.

## Clarifications

- 2026-12-15: Vincent asked for "the state of the API calls made to
  OpenRouter: a synthesis of what is waiting, processing, processed, when the
  job started and for how long". Storyboard page 16 (16a–16e) posted for
  approval; no code before it is approved.
- 2026-12-15: storyboard page 16 approved by Vincent ("I validate"). The
  panel's data comes with the routes the pages already poll (no separate
  `/calls` route); the group page gets its own route.
