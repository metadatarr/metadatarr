# Feature: PGS reference caption pictures (#170)

**Status**: storyboard approved by the maintainer (canvas page 12, boards 12a–12c), 2026-12-13.

## Why

When the reference track is an image subtitle (PGS), the Subtitles tab's
Reference column shows `[image subtitle]` and the video check shows nothing on
top, so the translation can't be compared with what the film says.

## What

- The clip dialog (Check on video…, Watch this moment, review queue) draws the
  reference's caption picture on top, as the film shows it, in place of the
  reference line (12a).
- The line table's Reference column shows the picture in place of
  `[image subtitle]` (12b).
- While it loads: "Cutting the English captions out of the file…"; a file whose
  index doesn't list the captions keeps `[image subtitle]`, with the reason (12c).
- A PGS track whose text the AI read keeps its text in the column; the dialog
  shows the picture.

## How

- `subtitles.PGSPicture`: a display set in its own colours (YCbCr palette, alpha).
- `subtitles.OpenPGS` / `PGSTrack.Pictures(from, to)`: reads only the display
  sets the Cues index near that stretch.
- `GET /api/items/{key}/subtitles/pgs/{stream}/caption?at=ms`: PNG; 404 no
  caption, 422 not indexed. Memory cache, 8 tracks. No AI, no database, read-only.

## Constitution check

Read-only for Plex (no new write). No new dependency, no migration, no setting.
Storyboard approved before UI code (principle III).
