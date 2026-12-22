# Feature Specification: Desktop-style redesign, one library list and guided screens

**Issue**: #257 | **Created**: 2026-12-21 | **Status**: Implemented, steps 1 to 9 (approved: storyboard pages 22 and 23, boards 22a–22x and 23a–23j, maintainer's word "Approve, start building", 2026-12-21)

## Why

Each feature added its own page, pill rows, help lines and yellow buttons. The
same items are listed by Libraries, Missing logos and Subtitles; Settings is one
very long page; everything on a screen has the same weight. The cartoon
"sticker" look does not suit a metadata tool. The maintainer asked for a
desktop-like application that uses the full page, a complete phone version, and
screens that are really easy to use and to understand.

This is a redesign of `web/`. What the app can do, when it writes to Plex and
what costs money do not change.

## Rules for every screen

- **R1 Actions, not pages.** A new feature is an action on items, a filter value
  or a saved view. It is not a new page or a new menu entry.
- **R2 One main button.** At most one primary (amber) button per screen: the
  suggested next step. Other actions are secondary, or under "More".
- **R3 A problem comes with its next step.** "French appears up to 2.4 s late"
  is followed by "Fix the timing".
- **R4 Plain words.** No "bible", "reference", "flagged", "bucket" or "PGS" in
  the main text. Say "names and tone", "used for timing", "to check", "image
  subtitles". Buttons have a text label; "…" means that a dialog or a choice follows.
- **R5 Color is status only.** Green good, orange needs work, red missing or
  failed, blue running, violet waiting for review, grey neutral. Amber is only
  for the main button, ticks and links. A selected row is grey. A status always
  has a label, never color alone.
- **R6 Help on demand**, except two things that are always visible next to the
  button: what is written to Plex, and what costs money.
- **R7 Phone is complete.** Every action exists under 768 px, with 44 px touch
  targets, bottom tabs, bottom sheets, and the main button at the bottom.
- **R8 Accessible.** Real buttons, labels, tables and tabs; keyboard use; WCAG
  AA contrast in both themes; visible focus; reduced motion respected.

## Look

| Token | Dark |
| --- | --- |
| Page / side menu / panel | `#0b0c0e` / `#131518` / `#17191d` |
| Border / subtle fill / selection | `#292d33` / `#23272e` / `#2a303a` |
| Accent (main button, ticks, links) | `#f5b83d` |
| Needs work | `#ffb48a` on `#4a2814` |

IBM Plex Sans for text, IBM Plex Mono for numbers and times, self-hosted, in
place of Fredoka. 1 px borders, 8–10 px corners, no hard shadows. Desktop table
rows are 42–46 px. The remaining values are read from the boards.

The theme choice works as today (saved choice, else the system setting). The storyboard only draws the dark one:
the light one uses the same roles with light values, checked for contrast.

## Screens

### Frame (22a, 22c)

Desktop: collapsible side menu (Overview, Library, Review with its count, Jobs
with the running count, Settings, then the libraries), a 60 px top bar with the
page title and its actions, and a status bar (what is listed, last scan, running
jobs, OpenRouter balance, spend this month). The page fills the window; lists
and panels scroll, not the whole page. Phone: five bottom tabs.

### Overview (22g, 22m)

- **What to do next**: results to check, French subtitles to get, logos to add,
  items to match. Each line has a count, a reason and one button that opens the
  right view. A line with nothing to do is hidden; when all are, say so.
- **New this week**: items added to Plex in the last 7 days
  (`items.plex_added_at`), with how many miss something. Shows the six newest
  that do, and what is missing. New episodes of one season are grouped ("3 new
  episodes"). "Fix these 8…" opens the New this week view with them ticked; "See
  all 12" opens it with nothing ticked.
- Libraries with health and Scan; Running now; Latest activity; AI spend.

### Library (22a–22e, 22s, 22w, 22x)

One list replaces the library page, Missing logos and Subtitles.

- **Views**: New this week, Subtitles to fix, Missing logo, Unmatched on TMDB,
  Everything. "Save current filters…" adds a named view, kept in the browser
  like today's list state. A view is only a set of filters, sort and columns.
- **Filters** in a side panel, with counts; a bottom sheet on the phone.
  Subtitle state (every state of today, "Ignored" included), library, type,
  audio, date added, what is missing, failing check.
- **Columns** depend on the view and can be chosen. New this week shows Images,
  Text and French subtitle side by side.
- **Details panel**: clicking a row opens it beside the list, with the item
  page's content and "Open full page". On the phone, a row opens the item page.
- **Selection bar**: actions for the ticked items. In New this week each button
  covers only the items that need it: "Get subtitles for 5…", "Add 4 logos…",
  "Translate 2 texts…".
- "What do these mean?" explains each state and what to do about it (22s).

### Item page (22f, 22k, 22l)

Tabs Overview, Images, Subtitles, Text, Checks, History. Previous and Next walk
through the list the user came from. The first box of a tab is the problem and
its fix.

- **Text (23a, 23g)**: every field is edited in place, with its status (good,
  empty, not in the library's language, changed) and the available fix: "Use it"
  for the TMDB text, "Translate with AI" with its price. Fixes only fill the
  field. One bar saves all changes to Plex. Leaving with unsaved changes warns.
- **Images (22k)**: poster, background, logo and square art, each with its status and
  "Change…" or "Choose…".
- **Choose an image (23b, 23h)**: what is in Plex beside the choice, then the
  candidates with language, source, size and "Too small". Same screen for the
  poster, background and square art.
- **Choose a logo (23c, 23i)**: preview over the item's background, on black, on
  white, or see-through. Below, the three AI options: make it sharper, put it in the
  library's language, design a new one.
- **Check an AI logo (23d)**: the source beside the result, with a short
  checklist, then use it, try again (price shown) or delete it. The checklist is
  a reminder and does not block the button.
- **Match to TMDB (23e)**: "Which film is it?", the item's file, a title and year
  search, and why each result fits or not.
- **History**: built from what is already stored (drafts, jobs, batch rows). No
  new recording.

### Many items at once (23f, 23j)

The review of a metadata batch shows the results as cards for images and as rows for
texts, already ticked except the doubtful ones (such as a logo in another
language), with "Change…" on each. "Write 10 logos to Plex" is the confirmation.

### Get subtitles (22r, 22t)

One dialog replaces the separate entry points: find an existing one, translate
with AI, make it from the audio, use my own files. Each option says when to use
it and its price. Then "Let me check it before it goes to Plex" or "Write good ones to Plex
for me (score of 85 or more)", which shows the minimum from the settings. The
existing plan screens stay behind "More options".

### Subtitle editor (22u, 22v)

One full screen in place of the sync view, the line table and the clip dialog:
the video with the subtitle on it, the lines with text and times edited in
place, and the timeline with "Fix this part". Move a line alone or with all that
follow, split, join, add, delete, undo and redo. Edits stay in the draft until
"Write to Plex…". The video keeps using the existing clip route.

### Review, Jobs (22h, 22i, 22n–22p)

Review is one inbox: the list on the left, the result on the right, only the
lines to check first, with the reason in plain words. Metadata batches wait here
too. Jobs is a table with filters and a details panel (steps, cost, log), and a
"What you can do" column for jobs that wait or failed.

### Settings (22j, 22q)

Sub-pages Connections, AI, Subtitles, Checks and artwork, Account and system.
One row per service with its state; the form opens in place. Presets and the
translation lab are under AI. Only Connections is drawn: the others use the same
rows and keep every setting of today.

## Settled where the boards were silent or differed

- **Audio is for one item.** The boards show "Make it from the audio" with two
  items ticked. The earlier decision (#239) stands: the option appears only for
  one film or episode.
- **No upload of the user's own image.** It does not exist today and is not added.
- **Import files…** in the Library's top bar first asks for the season, then
  opens the existing import (#253). Show and season pages keep their own button.
- **AI text with web search and its sources** (existing) stays, as a choice under
  "Translate with AI" on the Text tab.
- **Show and season pages** use the item page: same header and tabs, with an
  Episodes or Seasons list in place of the subtitle details.
- **Phone TMDB match** is board 23e in one column.
- **Old addresses keep working**: `/logos`, `/subtitles`, `/libraries/{key}`,
  `/bulk` and `/jobs/…` redirect to the matching view or page.
- Prices, titles and counts in the boards are examples. Prices come from the
  existing estimates.

## Build steps

Each step is one issue and one pull request, merged on its own and leaving the
app fully usable. A step moves the features it touches and removes the old screen
in the same pull request.

1. **Look and frame**: tokens, fonts, base components (button, chip, table,
   tabs, dialog, bottom sheet, field), side menu, top bar, status bar, phone
   tabs. Restyle the `*-sticker` utilities so that screens not yet rebuilt follow
   the new look.
2. **Library**: the one list, views, filters, details panel, selection bar,
   New this week, redirects. Server: date-added filter and per-area status on
   the item list.
3. **Overview**.
4. **Item page**: tabs, Text, Images, choosers, AI logo check, TMDB match,
   History, show and season pages.
5. **Many items at once** and the **Review** inbox.
6. **Get subtitles** dialog.
7. **Subtitle editor**.
8. **Jobs** and **Settings**.
9. **Clean-up**: remove the leftover sticker utilities, Fredoka and unused
   components, and check every item of the acceptance list.

A step that finds a screen the storyboard does not cover follows the rules above.
It goes back to the maintainer only when it needs a new flow.

## Acceptance

- **A1** Every action, filter and setting available before step 1 is still
  reachable after step 9. Step 1 writes that inventory in this folder
  (`inventory.md`); each step ticks what it moves.
- **A2** No new write to Plex and no new paid call; the confirmations of spec §8 are
  unchanged.
- **A3** Each screen matches its board at 1440×900 and 390×844, and has its
  empty, loading and error states.
- **A4** No horizontal page scroll at 360 px; keyboard and contrast rules (R8) checked.
- **A5** From the Overview, a user can fix a week of new media without opening
  another menu entry.
- **A6** Each step updates `docs/SPEC.md` §8, so that it describes the released app.
- **A7** The image stays under 25 MB (constitution VII).

## Out of scope

New checks, artwork types and text fields; uploading images; views shared
between browsers; the iOS app.
