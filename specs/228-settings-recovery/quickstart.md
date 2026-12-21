# Regression checks

Run the built app against the dev harness as described in CLAUDE.md. Use
synthetic inputs and intercept responses locally for the failure cases.

1. At 320, 390 and 1280 CSS pixels check that all five main links are visible
   and the nav has no horizontal overflow. Tab to Skip to content and verify
   Main receives focus. Fail a Jobs count request, then allow the next read.
2. In Settings enter a dummy TMDB token without saving. Save a changed log
   level. The success text belongs to Logging and the draft stays untouched.
   Repeat with both fanart keys, saving just one. Fail a credential save,
   verify inline feedback and retry without retyping the value. Confirm
   changing the text during a slow save keeps the newer draft.
3. Return a running scan from GET /api/scans/latest, then a 503, then a
   complete result. Check retained progress, disabled starts, last update,
   automatic recovery and no POST /api/scans. Repeat with Refresh status.
   Repeat with a failure on the first read, with no prior progress.
4. Move out of Libraries during a pending status read. Verify no poll is
   scheduled after navigating away.

Baseline at 61cc71d on the fake server in Chromium showed 173 px of nav
overflow at 320 px, an empty token after saving Logging and two status reads
with Scan all still disabled 4.2 seconds after first seeing progress.
