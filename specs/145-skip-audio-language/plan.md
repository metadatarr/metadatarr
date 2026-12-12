# Implementation Plan: Skip videos whose audio is in the library language

**Issue**: #145 | **Spec**: [spec.md](spec.md)

## Summary

`subtitleOverview` (`internal/server/subtitle_status.go`) calls the new
`OverviewRow.SkipAudio` after `SetState` when the setting is on. The state
`skipped_audio` is outside every "fixable" list (server batch, To do, plan
sheet), so no other filter changes. The UI adds the toggle, the To do pill and
the All tracks badge and tab.

## Constitution Check

| Principle | Status |
|---|---|
| I. One product spec | docs/SPEC.md updated |
| II. Issue first | #145 |
| III. Storyboard | page 06 approved 2026-12-12 before UI code |
| IV. Plex writes | none |
| V. Tests | `TestSkipAudio` |
| VI. No personal data | none |
| VII. Image | no dependency |
| VIII. APIs | no new call |

## Files

```
internal/settings/settings.go                setting subtitle_skip_audio
internal/subtitles/sync.go                   StateSkippedAudio, SkipAudio
internal/server/subtitle_status.go           applies it
web/src/routes/settings/+page.svelte         toggle
web/src/routes/subtitles/+page.svelte        pill
web/src/routes/subtitles/all/+page.svelte    badge, tab, dimmed rows
docs/SPEC.md
```
