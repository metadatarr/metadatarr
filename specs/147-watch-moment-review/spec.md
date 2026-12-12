# Feature Specification: "Watch this moment" in the review queue and the job page

**Feature Branch**: `claude/project-thread-yvboin` | **Issue**: #147 | **Created**: 2026-12-12 | **Status**: Approved (storyboard 06a–06d)

## Why

"▶ Watch this moment" (#125, #126) plays 30 s of the real video with both
subtitles, but only the studio's editor offers it. Drafts are now reviewed in
the review queue (#136) and on an AI job's page (#139), both drawn by
`DraftReview`, whose Sync view never got the button: the maintainer could not
find the preview in the deployed version.

## User Scenarios

### US1: Watch a downloaded file's moment from the review queue (P1)

In the review queue, a download's Sync view shows "▶ Watch this moment" under
the lanes when a line is selected or a stretch is zoomed, as in the editor
(storyboard 06a). It opens the same clip dialog (06b); "−0.5 s / +0.5 s" shift
the draft's lines of those 30 s, saved to the draft as the review's own re-timing.

### US2: Watch an AI translation's moment from the job page or the queue (P1)

An AI translation has no Sync view (its timing is the reference track's). The
"selected line" card on the right shows "▶ Watch this moment" (06c). The
dialog has no nudge buttons: the timing is not the AI's to fix (06d).

## Requirements

- FR-001: The clip plays the version (media index) that holds the draft's
  reference track, as in the editor; the reference is named by its language.
- FR-002: Nothing is written to Plex from the dialog; Validate stays the only write.
- FR-003: No server change, no migration, no new setting or dependency.

## Out of scope

- The Plex HTTP 400 on a second clip right after the first: #148.
