# Implementation Plan: One subtitle journey

**Branch**: `feat/136-one-subtitle-journey` | **Date**: 2026-12-12 | **Spec**: [spec.md](spec.md)

## Summary

Rename the subtitle batch to "Find subtitles" in the web UI, turn the plan's
"Send every one to Review instead" checkbox into two radio buttons, make the run
page progress-only with a link to Review, drop the `/bulk` `subtitles` action and
every UI path to it, and update spec §8.

## Technical Context

Svelte 5 + TypeScript (`web/src`), Go 1.26 (`internal/server/bulk.go`). Tests:
`go test ./internal/server`, `npm run check`. No migration, no new dependency,
no new setting.

## Constitution Check

| Principle | Status |
|---|---|
| I. One product spec | §8 updated in the same PR |
| II. Issue first | #136, branch `feat/136-one-subtitle-journey` |
| III. Storyboard | approved (04a–04e) before any UI code |
| IV. Plex writes | unchanged: Find subtitles writes as before; one batch path to the save route is removed |
| V. Tests | bulk test asserts `subtitles` is refused; batch tests apply through the save route |
| VI. No personal data | fake titles only |
| VII. Image | no dependency |
| VIII. APIs | unchanged |

## Project Structure

```
web/src/lib/components/PlanSheet.svelte      radio choice, wording
web/src/routes/subtitles/+page.svelte        labels
web/src/routes/subtitles/all/+page.svelte    labels, no tab button, Ready -> Review
web/src/routes/subtitles/batch/+page.svelte  progress only, link to Review
web/src/routes/items/[key]/subtitles/[lang]/+page.svelte  label
web/src/routes/bulk/+page.svelte             subtitle bits removed
web/src/routes/settings/+page.svelte         section title
internal/server/bulk.go, jobs.go             drop bulkSubtitles
internal/server/subtitle_batch_test.go       apply via the save route
docs/SPEC.md                                 §8
```

## Complexity Tracking

None.
