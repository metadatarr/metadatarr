# Implementation Plan: Retry several failed jobs at once

**Issue**: #150 | **Spec**: [spec.md](spec.md)

## Summary

A new route `POST /api/jobs/retry` (`internal/server/jobs.go`
`handleRetryJobs`) loops over the ids, skips the ones that are not failed and
calls `ai.RetryJob` for the others. The Jobs list (`web/src/routes/jobs/+page.svelte`)
adds a checkbox column for failed jobs, a "select all failed" header box, a
sticky bar with Clear and Retry, and a result banner. The dev harness starts
with three batch jobs refused for a too-low balance.

## Constitution Check

| Principle | Status |
|---|---|
| I. One product spec | docs/SPEC.md (AI jobs, List) updated |
| II. Issue first | #150 |
| III. Storyboard | page 07 approved 2026-12-12 before UI code |
| IV. Plex writes | none |
| V. Tests | `TestRetryJobs` |
| VI. No personal data | none |
| VII. Image | no dependency |
| VIII. APIs | the retried requests only, as a single Retry |

## Files

```
internal/server/jobs.go                  handleRetryJobs
internal/server/server.go                route
internal/server/jobs_retry_test.go       TestRetryJobs
internal/server/zz_devharness_test.go    three refused batch jobs
web/src/routes/jobs/+page.svelte         checkboxes, bar, banner
docs/SPEC.md
```
