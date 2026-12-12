# Implementation Plan: "Uploaded" instead of "ready" for AI translation jobs

**Issue**: #138 | **Date**: 2026-12-12 | **Spec**: [spec.md](spec.md)

## Summary

The server reads what became of each finished translation's draft
(`subtitles.Store.DraftStates`) and adds it to the job JSON (`jobView` in
`internal/server/jobs.go`); `OnJobReady` returns a log note, so the auto-write
path logs whether it wrote or held the translation. The review screen moves
from `/subtitles/review` into `DraftReview.svelte`, used by the queue and by
the job page while it waits in review.

## Technical Context

Go 1.26, Svelte 5 + TypeScript. Tests: `go test ./internal/server ./internal/ai`,
`npm run check`. No migration, no new dependency, no new setting.

## Constitution Check

| Principle | Status |
|---|---|
| I. One product spec | §Jobs updated in the same PR |
| II. Issue first | #138 |
| III. Storyboard | page 05 (05a–05c) approved 2026-12-12 before UI code |
| IV. Plex writes | unchanged: the job page's Validate calls the same save route as Review |
| V. Tests | `TestJobOutcome` (uploaded by AI checks and by you, held back, discarded, filters) |
| VI. No personal data | fake titles only |
| VII. Image | no dependency |
| VIII. APIs | no new external call |

## Project Structure

```
internal/subtitles/store.go                 DraftStates
internal/ai/drafter.go, jobs.go             OnJobReady returns a log note
internal/server/subtitle_ai.go              autoWriteTranslation answers its note
internal/server/jobs.go                     jobView, outcome filters
internal/server/subtitle_ai_test.go         TestJobOutcome
web/src/lib/components/DraftReview.svelte   the review screen, shared
web/src/routes/subtitles/review/+page.svelte  the queue around it
web/src/routes/jobs/[id]/+page.svelte       in review / uploaded steps, inline review
web/src/routes/jobs/+page.svelte            statuses, filters
docs/SPEC.md                                §Jobs
```

## Complexity Tracking

None.
