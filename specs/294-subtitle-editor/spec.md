# Feature Specification: A real subtitle editor

**Issue**: #294 | **Created**: 2026-12-22 | **Status**: Approved (storyboard 26a–26j, 2026-12-22)

## Why

The editor shows a video, a list and a timeline that each go their own way. #292
repaired the video and linked the timeline to it. The maintainer wants a real
subtitle editor that works with a finger as well as with a mouse.

## User Scenarios

### US1: Watch and follow (P1; 26a, 26g)
Playing moves one playhead. The line it is in is the current line, everywhere:
on the video, in the list (which scrolls along) and on the timeline.

### US2: Go anywhere (P1; 26a, 26g)
The playhead stays in the middle and the film slides under it. Dragging the
timeline moves the film; a tap on a block, on a line or on the film bar goes there.

### US3: Correct the words (P1; 26b, 26e, 26h)
"Edit text" opens the text and the keyboard. The line repeats in the video while
it is edited. "Next line" goes on without closing the keyboard.

### US4: Correct the time (P1; 26c, 26i)
The current line has two handles. The sound wave shows where the voice starts.
"Set here" puts the start or the end at the playhead, also while playing.

### US5: Several lines at once (P2; 26d)
"Select" shows a tick on each line; "From here to the end" ticks the rest. They
move together, or are joined or deleted.

### US6: Find and replace (P2; 26f)
Each match is shown before and after, with a tick, then replaced in one step.

## Requirements

- **FR1 One current line.** The line under the playhead, or the last one passed.
  It stays current while it is edited or its times change.
- **FR2 The keyboard opens only** on "Edit text", on a double tap or double click
  on a line's text, or with Enter. Never on a tap on a line.
- **FR3 No accident.** Only the current block (or the selected lines) can be
  dragged. A move under 4 px is a tap. Handles are 44 px wide to the touch.
- **FR4 Own controls.** Line before, play, next line, time, Repeat, speed (0.5×,
  0.75×, 1×, 1.5×), the other subtitle on or off, full screen of picture and
  words. The browser's own video controls go away.
- **FR5 The list follows** while playing. Once the user scrolls it, it stops and
  shows "Back to the line playing".
- **FR6 Moving is immediate.** Lines, words and playhead follow the finger; the
  picture follows when the finger stops (Plex takes 0.3 to 1.6 s for a far jump).
- **FR7 Sound wave.** Drawn in the browser from the audio the player already
  loads: no server work, no extra stream. A stretch not loaded yet has no wave.
- **FR8 Set here** also works while playing.
- **FR9 Reading speed** under the text: characters a second, with "easy to read"
  or "too fast to read", on the limit the checks already use.
- **FR10 Several lines** move by 0.1 or 1 s, or so that the first starts at the
  playhead. This replaces "Move: only this line / this line and all after it" on
  a tablet and a desktop; the phone keeps that choice (26i).
- **FR11 Find and replace** works on the subtitle's own lines, whole words by
  default. One undo brings everything back. "Find" alone still filters the list.
- **FR12 Full page.** The editor hides the app's side menu, on every size.
- **FR13 About this subtitle** (compared with, from, sync) moves to "More".
- **FR17 No more "Check it on the video" dialog** (maintainer, 2026-12-22). The
  editor is where the video is watched. The dialog opens today from "More" in the
  editor, from Review's "More", and from
  "Watch" on each line in Review.
  - In the editor, the item goes. The doubtful lines are the "To check" tab: a tap
    on one moves the video there. The start, the middle and the end are one tap on
    the film bar.
  - In Review, the "More" item goes, as "Open editor" is already there. "Watch" on
    a line opens the editor on that line (`&line=`), and Back returns to the same
    place in Review.
  - "Count it as checked by you" becomes "It is right: mark it as checked" in the
    editor's "More", shown when the track can be recorded as such, as today.
  - "0.5 s earlier / later" for 30 s of lines becomes "Select" (FR10).
  - `ClipDialog`, `momentsOf` and what only they use are deleted.
- **FR14 Keys**: Space plays, J and K change line, Enter edits, [ and ] set the
  start and the end, the arrows move the playhead by 0.1 s (1 s with Shift), R
  repeats, Ctrl Z undoes. P keeps playing the line.
- **FR15** Touch targets are 44 px; every action works at 360 px.
- **FR16** Every change stays in the draft. Only "Write to Plex…" writes, as today.

## Unchanged

Drafts, undo, "Fix this part", the AI check, writing by
hand, picture subtitles, and the server's routes.

## Out of scope

Styles, colours and position of the words; AI rewriting of a line; a waveform of
the whole film; the iOS app.

## Good to know

Tested on a real episode through the maintainer's server (2026-12-22): Plex's
playlist covers the whole film and answers any segment, forwards and backwards.
Its audio is MP3; hls.js hands it over in `BUFFER_APPENDING`, and
`decodeAudioData` takes about 15 ms for 3 s. Safari itself was not tested.

## Acceptance

1. On an iPad, tapping ten lines in turn never opens the keyboard.
2. Dragging the timeline moves the video, and the words on it, to the same moment.
3. While playing, "Set here" at the start of a voice sets the time to within 0.1 s
   of the playhead.
4. The current line is the same on the video, in the list and on the timeline.
5. Moving 200 lines or replacing a name is undone with one Undo.
6. Every action works at 360 px and with the keyboard alone.
7. No screen opens a video dialog. From a line in Review, the editor opens on that
   line, and Back returns to Review.
