# Plan

Use existing Svelte components, settings PUT and scan GET routes. Keep input
drafts and per-control feedback in component memory. Cancel polling timers
on teardown, serialize status reads and block new starts while status is
unknown. Use native headings, anchor links and wrapping flex layout.

## Constitution check

I–II · Update the product spec and link issue #228 on its own branch.
III · [Storyboard](storyboard.md) approved by the maintainer, recorded in spec.md.
IV–VIII · No new Plex writes, providers, dependencies, storage or API routes.
Use synthetic examples and test interrupted requests with fixtures.
