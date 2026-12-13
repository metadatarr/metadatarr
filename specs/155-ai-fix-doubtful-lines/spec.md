# Feature Specification: Check and fix doubtful lines with a cheap AI pass

**Feature Branch**: `claude/project-thread-1lwt7m` | **Issue**: #155 | **Created**: 2026-12-13 | **Status**: Draft (storyboard 08a–08c waiting for approval)

## Why

A downloaded subtitle, once re-timed to the reference track, often shows many
"doubtful" lines in Review (112 of 608 on a real episode). Most are not wrong:
translators often put one reference line on two subtitle lines, or two
reference lines on one. Pairing is one line to one line, so:

- a subtitle line that covers two reference lines is paired with one of them,
  and the other reference line shows "no line here" although its text is on screen;
- the subtitle line keeps the file's own timing, often shorter than the two
  reference lines it covers, so it is "too fast to read".

Checking these by hand is slow, and an AI translation of the whole file costs
10 to 50 times more than needed. A small pass of the subtitle model over the
doubtful rows only can tell the harmless ones apart and fix the others.

## User Scenarios

### US1: Split and merged lines read as one row (P1, no AI)

In a download's review table, a subtitle line that covers two reference lines,
or two subtitle lines that share one reference line, show as one row with both
sides, noted "2 English lines in 1 French line" (or "1 English line in 2 French
lines"). A reference line is "no line here" only when no subtitle line overlaps
it. A row is doubtful only for its own issues (too fast, overlap, AI meaning…),
not for the pairing (storyboard 08a).

### US2: Check and fix the doubtful lines with AI from Review (P1)

The review screen of a download (Review queue and job page) shows a card
"✦ Check and fix N doubtful lines" with the estimated cost and the model, like
the PGS reading card. Only the doubtful rows and two rows around each are sent,
in batches. Once done (storyboard 08b):

- **Fixed by AI**: a line re-timed to the reference lines it translates (split
  or merged lines: no longer too fast), a missing line written, or a line that
  says something else reworded. Each shows what it was and why, with Undo.
- **OK as is**: rows the AI found fine (a split or merge, a free translation),
  with its one-line reason; no longer counted as doubtful.
- **Still doubtful**: what the AI could not fix, with its reason.

"Undo all AI fixes" restores the downloaded file's lines. The cost is shown on
the card. Nothing is written to Plex before Validate.

### US3: Find subtitles fixes each file after its check (P2)

The Find subtitles plan has "✦ Check and fix doubtful lines with AI", on by
default when AI is set up, with the cost per file (storyboard 08c). Each file
kept after its AI check gets the pass; with "Write good matches to Plex", the
AI checks score is computed on the fixed file.

## Requirements

- FR-001 (grouping): rows are built from overlaps. A cue overlapping a second
  reference line by ≥ 50 % of that line's duration joins it to the row; two
  cues whose best match is the same reference line share a row. "no line here"
  uses the analysis' `ref_matched`. Pure function, unit-tested; the iOS app is
  not affected (no check or score changes).
- FR-002 (what is sent): each doubtful row plus 2 rows before and after, with
  times and both texts; windows that touch are merged; at most 40 doubtful rows
  per request; no system prompt beyond a short instruction; JSON answer.
- FR-003 (answer): per doubtful subtitle line or reference line: `ok`,
  `retime` (the reference lines it translates), `rewrite` (new text), `add`
  (text for a reference line with nothing), or `wrong` (reason). Invalid
  answers are retried once, then that batch is left as is.
- FR-004 (timings are computed, not invented): a re-timed line takes the span
  of the reference lines it translates; lines sharing that span split it by
  their length in characters. A move over 3 s is refused (left doubtful).
- FR-005 (draft only): fixes change the draft's lines and are stored with
  their before/after so each can be undone; the analysis is recomputed. No
  write to Plex: Validate (or the AI checks score in "Write good matches to
  Plex") stays the only write.
- FR-006 (cost): the estimate is computed from the rows to send and the model's
  price before anything is sent; the real cost is stored with the draft.
  Expected: well under $0.01 per file with the default flash-lite model.
- FR-007 (limits): not offered when AI is not set up, on AI translations (they
  have their own review), when the sync score is under the threshold (the
  timing drifts: the studio fixes that), or over 300 doubtful rows (likely the
  wrong file).
- FR-008: the model is the subtitle model (`ai_model_subtitle`, the AI check's);
  no new setting. One migration adds the fixes and their cost to the draft.

## Out of scope

- Fixing AI translations (they have flags and their own review step).
- Re-checking files already written to Plex.
- The iOS app (it can follow from the spec later).

## Success criteria

- SC-001: on a real episode with many split/merged lines, doubtful rows drop
  by at least half after the pass, for under $0.01.
- SC-002: every AI change can be undone and nothing reaches Plex without
  Validate or the AI checks score.
