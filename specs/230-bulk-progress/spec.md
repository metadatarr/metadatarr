# Report approved batch work accurately

Issue #230 · Storyboard pending maintainer review

A library owner selects some prepared changes. The batch page must count only
the rows accepted by Apply, including when reopened from Jobs. A failed
write counts as processed and must never be reported as written. A successful
background refresh must not hide an error from Apply, Stop or Clear.

## Acceptance examples

- Five eligible rows, three approved, two written and one failed show three
  processed out of three. Two excluded rows are distinct from skipped items.
- After navigation the approved set comes from the response, independent of
  local checkbox state. Pre-approval changes do not affect earlier jobs.
- A rejected Apply followed by a successful read still explains the rejection.
  A new attempt clears the previous action error. Poll errors clear on recovery.
- An older response without approval metadata never invents a denominator.
- A completed or interrupted row labelled failed has a visible reason. A user
  can inspect the reason before choosing whether to prepare another batch.

The existing Apply confirmation and the actions sent to Plex remain unchanged.
