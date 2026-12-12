# Feature Specification: One subtitle journey

**Feature Branch**: `feat/136-one-subtitle-journey`

**Created**: 2026-12-12

**Status**: Approved

**Storyboard**: approved — "04 One subtitle journey" (04a–04e) on the maintainer's
storyboard canvas, approved in the project thread on 2026-12-12.

**Input**: Issue #136. The subtitle pages name one batch four ways and offer three
overlapping places to check drafts (found in the spec read of #134).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - One name: Find subtitles (Priority: P1)

The user sees one name for the batch that searches, downloads, re-times and checks
subtitles: **Find subtitles**, on every button, the plan, the run page, the Jobs row
and Settings.

**Independent Test**: no "Auto download", "batch fix" or "Download with AI checks"
is left in the UI.

**Acceptance Scenarios**:

1. **Given** the subtitle list, **When** a To do row is shown, **Then** its action reads "Find subtitles…".
2. **Given** rows are ticked, **When** the selection bar shows, **Then** it offers "Find subtitles (N)…".
3. **Given** an item's studio, **When** it opens, **Then** "Find subtitles…" is the first action on top.

### User Story 2 - The write-or-review choice lives in the plan (Priority: P1)

**Acceptance Scenarios**:

1. **Given** AI is set up, **When** the Find subtitles plan opens, **Then** it offers two radio buttons, "Write good matches to Plex" (default, mode `ai_checks`) and "Send every file to Review" (mode `manual`), and Start is the confirmation.
2. **Given** AI is not set up, **When** the plan opens, **Then** it says every file waits in Review and shows no choice.

### User Story 3 - Review is the only place to check drafts (Priority: P1)

**Acceptance Scenarios**:

1. **Given** a Find subtitles run left drafts, **When** its page shows, **Then** it lists progress only and links "Review the N waiting" to `/subtitles/review`; it has no Apply button.
2. **Given** All tracks' *Ready to apply* tab, **When** drafts are shown, **Then** its action opens Review, not `/bulk`.
3. **Given** the API, **When** `POST /api/bulk` is sent with `"action": "subtitles"`, **Then** it answers `400`.

### User Story 4 - Pick another file on the draft (Priority: P2)

Storyboard 04f, approved 2026-12-12.

1. **Given** an item with a readable reference, **When** its studio opens, **Then** the top bar offers Find subtitles and no "Find a subtitle…".
2. **Given** a draft made from a downloaded or uploaded file, **When** it is open, **Then** "Pick another file…" opens the same search results.
3. **Given** an item without a readable reference, **When** its studio opens, **Then** "Find a subtitle…" takes Find subtitles' place (Find subtitles can't time a file without one).

### Edge Cases

- A run still searching: the page keeps polling; the Review link counts only ready drafts.
- No draft waiting: the Review link is hidden.
- The All tracks *No subtitle* tab loses its own "Find subtitles… (N)" button; the selection bar still has it.

## Requirements *(mandatory)*

- **FR-001**: Every UI label for the subtitle batch reads "Find subtitles".
- **FR-002**: The plan's choice between `ai_checks` and `manual` is a pair of radio buttons.
- **FR-003**: Drafts are applied only from the review queue or the item studio (the save route).
- **FR-004**: The `/bulk` `subtitles` action is removed (API and page).
- **FR-005**: No Plex write is added or removed: Find subtitles writes exactly as before (constitution IV).

## Success Criteria

- **SC-001**: One name and one review path, as storyboard 04.
- **SC-002**: `make test` passes; spec §8 describes the same journey.
