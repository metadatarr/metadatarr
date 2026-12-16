# Feature Specification: Status bar of each show on the Subtitles list

**Issue**: #213 | **Created**: 2026-12-16 | **Status**: Storyboard awaiting approval (canvas page 17, boards 17a–17c)

## Why

On `/subtitles` a show row carries one pill: "N to fix" or "N episodes". A show
with every episode in sync and a show with most of its episodes forced-only or
without a reference look the same until the row is opened. The maintainer wants
each show's state at a glance: green when it is fine, amber when something
needs a look. The "N episodes" pill is also unreadable in dark mode (#211).

## User Scenarios

### US1: Read a show's state at a glance (P1)

On the Subtitles list, under any filter, each show row has a bar of all its
episodes split by state, and a short label naming the worst part. A row that is
all green with "✓ All in sync" needs nothing; red, blue or amber parts tell
what kind of work is left and how much.

### US2: See the breakdown (P2)

Hovering or focusing the bar (a long press on a phone) shows the show's
episode count and each state with its count, e.g. "20 episodes · 11 in sync ·
3 no reference · 6 no subtitle, no reference". A click or tap on the bar opens
the show's episodes in place, like ▸.

### US3: Same at phone width and in dark mode (P1)

At 375 px the bar takes the row's second line, stretched between the
checkbox column and the label and button ("Open →"). In dark mode the fills
keep their colours and dark outlines; labels are in the theme's text colour.

## Requirements

- FR-001: Each **show** row on `/subtitles` shows a horizontal bar with one
  part per category, sized by its share of the show's episodes, in this order:
  - **green** (`grass`): in sync: `synced`, `validated`, unless the ✦ AI check
    scores under the minimum (85);
  - **red** (`cherry`): to fix: `missing`, `desync`, a ✦ AI check under the minimum;
  - **blue** (`sky`): being worked on: `in_progress`, `ready` (waiting for review);
  - **amber** (`sun`): warning: `no_reference`, `missing_no_ref`,
    `forced_only`, `unchecked`, `error`, `missing_audio`.
- FR-002: The bar counts **all** of the show's episodes in the library and
  audio filters, whatever the state filter or search; `ignored` and
  `skipped_audio` episodes are left out. A show whose episodes are all
  ignored keeps today's "Ignored" badge instead of a bar.
- FR-003: Any category with at least one episode gets a part at least 5 px
  wide; parts are separated by a 2 px line in the outline colour, so they also
  differ without colour.
- FR-004: Next to the bar, a label in words with a dot of its colour, by
  priority: "N to fix" (red) > "N in progress" / "N to review" / "N being
  worked on" when both (blue) > the warning ("N forced only", "N no
  reference", "N not measured", or "N warnings" when mixed; amber) > "✓ All in
  sync" (green). Labels have a fixed width on desktop so the bars line up.
- FR-005: The bar has `role="img"` and an `aria-label` with the full
  breakdown (US2's text), also shown as its tooltip on hover and focus.
- FR-006: The show row's former pill ("N episodes" / "N to fix" / "N <state>")
  is removed; the episode count stays in the row's second line. Movie rows keep
  their single state badge, unchanged.
- FR-007: The page's in-sync summary bar uses the same four colours and order,
  for every counted item.
- FR-008: No API or database change: `GET /api/subtitles` already returns each
  episode's state and AI check. No Plex write.
- FR-009: Dark mode: segment fills unchanged, outlines `--color-line`, empty
  track `--color-paper`, label text `--color-ink`.

## Out of scope

- A bar per season inside an opened show, and a bar on the show's own page.
- Clicking a part to filter the list to that state.

## Storyboard

Canvas "Metadatarr docker storyboards", page **17 Show status bar**:
17a list in light mode (with the tooltip), 17b dark mode, 17c phone 375 px
light and dark. One show's red and blue parts in 17a are a made-up state to
show every colour.
