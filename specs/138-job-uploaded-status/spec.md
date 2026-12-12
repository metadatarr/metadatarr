# Feature Specification: "Uploaded" instead of "ready" for AI translation jobs

**Feature Branch**: `claude/project-thread-a4s1g2` | **Issue**: #138 | **Created**: 2026-12-12 | **Status**: Approved (storyboard 05a–05c)

## Why

An AI translation job ends on the step "ready", on its page and in the Jobs
list, whether its subtitle was written to Plex (`auto_write`, #119) or waits
for a review. The user cannot tell from the job where the subtitle is.

## User Scenarios

### US1: A translation written to Plex says "uploaded" (P1)

A translation started with "Write good matches to Plex" that passes the AI
checks ends with "in review" skipped ("skipped: AI checks 98 ≥ 85") and
"uploaded" done ("in Plex · written by the AI checks"). Its badge says
"uploaded"; the page links to the studio.

### US2: A translation waiting for the user is reviewed in the job page (P1)

Any other finished translation stops on "in review" ("waiting for you", with
"AI checks 71 < 85" when auto-write held it back; "Plex refused" when the
upload failed). The job page shows the draft's review screen inline (the same
as `/subtitles/review`); Validate writes it and the job turns "uploaded"
("checked by you", "written by you"); Reject makes it "draft discarded".

### US3: The Jobs list shows the outcome (P2)

Each finished translation's status is "● uploaded · AI checks N", "● uploaded
· by you", "◐ in review" or "— draft discarded". The "Ready" filter splits into
"In review" and "Uploaded".

## Requirements

- FR-001: The outcome is read from the job's draft (saved, who wrote it,
  deleted); nothing new is stored, no migration.
- FR-002: `GET /api/jobs` and `GET /api/jobs/{id}` add `outcome`,
  `written_by`, `ai_score`; the detail adds `auto_write`, `checks_score`,
  `checks_min` and `held`.
- FR-003: `GET /api/jobs?state=in_review|uploaded` filters on the outcome.
- FR-004: An `auto_write` translation logs what became of it.
- FR-005: Lab runs keep "ready" ("sample translated").
- FR-006: Writes to Plex are unchanged: only Validate (the save route) and the
  existing auto-write path write.

## Clarifications

- 2026-12-12: the pipeline ends on two steps, "in review" then "uploaded"; an
  auto-written job goes straight to uploaded (Vincent).
- 2026-12-12: "in review" shows the item's review screen in the job page, no
  new page (Vincent).
