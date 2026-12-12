# Feature Specification: Skip videos whose audio is in the library language

**Issue**: #145 | **Created**: 2026-12-12 | **Status**: Approved (storyboard 06a–06c)

## Why

A video whose audio is already in the library's language needs no subtitle in
that language. Today such rows still show as "No subtitle (audio)" or "Out of
sync" and are picked up by Find subtitles.

## User Scenarios

### US1: One setting skips them (P1)

Settings → Subtitle studio has a toggle "Skip videos whose audio is already in
the library language" (off by default). When on, a video with an audio track
in its library's subtitle language leaves the To do list, its counts and Find
subtitles.

### US2: They stay visible in All tracks (P2)

All tracks lists them dimmed with the badge "Skipped · audio in library
language", and a "Skipped" tab. The To do page shows a pill with how many are
skipped, linking to All tracks and Settings.

## Requirements

- FR-001: Setting `subtitle_skip_audio` (`on`/`off`, default `off`, env
  `METADATARR_SUBTITLE_SKIP_AUDIO`).
- FR-002: With it on, a row whose audio includes its language and that would
  be on the To do list (no subtitle, out of sync, not measured, measure failed)
  gets the state `skipped_audio`. In sync, validated and forced-only rows,
  running AI jobs and waiting drafts keep their state.
- FR-003: `skipped_audio` rows are not fixable: the To do counts and the Find
  subtitles batch leave them out; the background sync measure does not read
  them.
- FR-004: No migration, no Plex write.

## Clarifications

- 2026-12-12: the intent is French audio, not French subtitles (Vincent);
  "French" is the library language, a toggle, not a language list.
