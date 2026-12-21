# Implementation plan

Use the approved flag on GET /api/bulk rows from #225. Derive a single
summary shared by the write step and the live progress text. Never reconstruct
a past confirmation from the current browser's checkbox defaults. Distinguish
action feedback from polling errors. Preserve existing labels for skipped rows.

## Constitution check

Visible changes are gated on storyboard approval. No new Plex writes, storage,
dependencies, credentials, API requests or changes to scoring are needed.

## Verification

Exercise partial selection, all successes, all failures, skipped rows, interrupted
writes, a page reload during Apply, an older payload and a rejected action
followed by a successful refresh. Check mobile wrapping and wide layout. Use
synthetic data and the browser suite in #229. Run Svelte check and build.
