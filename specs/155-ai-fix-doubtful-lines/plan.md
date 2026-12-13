# Implementation Plan: AI fix of doubtful lines (#155)

## Constitution Check

- Plex writes: none added. Fixes go to the draft; Validate (or the existing
  AI checks score of Find subtitles) stays the only write. ✔
- Storyboard first: page 08 (08a–08c) approved by the maintainer 2026-12-13. ✔
- Gentle with external APIs and money: only doubtful rows sent, batched,
  estimated before running; no new dependency. ✔
- Checks and scoring: no check changes; the shared fixtures are untouched. ✔

## Design

- `internal/subtitles/rows.go`: `Rows` (grouping, union-find over overlaps),
  `FixBatches` (windows of ±2 rows, ≤ 40 doubtful rows a batch),
  `ApplyFixes` (computed timings, 3 s limit), `UndoFix`.
- `internal/ai/subtitle_fix.go`: prompt, JSON parsing (one retry), 4 requests
  at a time, `EstimateFix` from the model's listed price.
- `internal/server/subtitle_fix.go`: `GET/POST …/drafts/{id}/fix`,
  `POST …/fix/undo`; the draft view gains `rows`; the batch runs it
  (`ai_fix`) after the AI check.
- Migration 0034: `subtitle_drafts.ai_fixes`, `ai_fix_cost`, `ai_fix_model`;
  `subtitle_batch.ai_fix`.
- UI: `DraftReview` (rows, tabs, card, Undo), `PlanSheet` (option).
