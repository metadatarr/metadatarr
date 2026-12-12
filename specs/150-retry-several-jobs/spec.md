# Feature Specification: Retry several failed jobs at once

**Issue**: #150 | **Created**: 2026-12-12 | **Status**: Approved (storyboard 07a–07b)

## Why

When the OpenRouter balance runs out, a whole run of AI translation jobs fails
together ("the OpenRouter balance is too low for this batch: add credits",
"OpenRouter refused the batch"). After topping up, each one had to be opened
and retried from its own page.

## User Scenarios

### US1: Select failed jobs and retry them together (P1)

On the Jobs list, each failed job has a checkbox; other rows have none. The
header checkbox selects every failed job in the list (All or the Failed
filter). A bar at the bottom says how many are selected, shows the OpenRouter
balance, and offers Clear and "Retry N jobs".

### US2: See what happened (P1)

After the retry, a banner says how many jobs were retried and names the ones
skipped because they were no longer failed (finished or retried meanwhile).
The retried jobs go back to running in the list.

## Requirements

- FR-001: `POST /api/jobs/retry` `{"ids": [...]}` (1 to 500 ids) →
  `{"retried": [...], "skipped": [...]}`. Each failed job is retried as
  `POST /api/jobs/{id}/retry` does (`ai.RetryJob`: only its failed requests
  are sent again); a job that is not failed, or unknown, is skipped.
- FR-002: Only failed jobs can be selected in the UI; a job that leaves the
  failed state drops out of the selection.
- FR-003: No confirmation dialog, as for the job page's Retry; no Plex write;
  no migration.
