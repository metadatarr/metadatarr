# Feature: Final check on video from the item page (#168)

**Status**: storyboard approved by the maintainer (canvas page 11, boards 11a–11c), 2026-12-13.

## Why

On the item page's Subtitles tab (v0.53.0), "▶ Watch this moment" only appeared
after selecting a line or zooming in on the sync view, so a final check of the
subtitle against the real video, where it is saved, looked missing.

## What

- **▶ Check on video…** next to "Save to Plex…" and on the open Plex track's row.
- It opens the clip dialog over a few moments in film order: start, up to 3
  doubtful lines (AI meaning first, then no reference line, then other issues),
  middle, end; moments in the same 30 s merged.
- Chips per moment, Previous / Next, "✓ Looks right · next", Try again / Skip
  when Plex can't stream one, then a summary that can mark the track checked
  (local only: AI checks "keep", or "Mark as validated" without a reference).
- "▶ Watch this moment" also in the sync view's whole-film view.
- One clip at a time (#148): previous Plex transcode sessions are stopped before
  a start, the dialog's close stops its item's sessions, and a start refused with
  HTTP 400 is retried once after Plex's decision call.

## Constraints

- Nothing is written to the Plex library from the check (stopping a transcode
  session is not a library write).

## Acceptance

- [x] Storyboard approved
- [x] Button visible without selecting or zooming
- [x] Moments: start, doubtful lines, middle, end; Previous / Next
- [x] No Plex library write
- [x] docs/SPEC.md updated
