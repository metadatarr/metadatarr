# #228 Preserve settings drafts and recover status

**Storyboard** · [Approved screens](storyboard.md).

## Clarifications

The maintainer approved the combined storyboard for #224, #228 and #230 before UI implementation with “Approve all three UI storyboards”.

1. An administrator editing several settings can save one without losing
   unrelated drafts. A failed save keeps the input. Each save shows local
   feedback. Environment values stay read-only.
2. All primary links are visible on narrow screens. Keyboard users can skip
   the header. The Jobs badge distinguishes an unavailable count from zero.
3. Libraries keeps the last successful view on an interrupted status read.
   Retry automatically with a bounded delay and allow a manual status read.
   Only a deliberate scan action may start a scan.
