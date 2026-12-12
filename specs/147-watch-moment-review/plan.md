# Implementation Plan: "Watch this moment" in the review queue and the job page

**Issue**: #147 | **Date**: 2026-12-12 | **Spec**: [spec.md](spec.md)

## Summary

`DraftReview.svelte` passes `onwatch` to `SyncView` and adds the button to the
AI translation's "selected line" card; both open the existing `ClipDialog`.
On opening, it reads the item's subtitle info (`GET /api/items/{key}/subtitles?lang=`)
to pick the version holding the reference track and the reference's language.
`ClipDialog`'s `onnudge` becomes optional: without it, no nudge buttons.

## Technical Context

Svelte 5 + TypeScript. Checks: `npm run check`, `make test`. No Go change.

## Constitution Check

| Principle | Status |
|---|---|
| I. One product spec | §8 Sync view paragraph updated in the same PR |
| II. Issue first | #147 (and #148 for the second-clip bug) |
| III. Storyboard | page 06 (06a–06d) approved 2026-12-12 before UI code |
| IV. Plex writes | unchanged: the dialog never writes; Validate does |
| V. Tests | no server change; `svelte-check`, tried in the dev harness |
| VI. No personal data | fake titles only |
| VII. Image | no dependency (hls.js already there) |
| VIII. APIs | the clip routes as before, one more read of the subtitle info |

## Project Structure

```
web/src/lib/components/DraftReview.svelte   onwatch, button in the selected-line card, ClipDialog
web/src/lib/components/ClipDialog.svelte    onnudge optional
docs/SPEC.md                                §8 Watch this moment
```
