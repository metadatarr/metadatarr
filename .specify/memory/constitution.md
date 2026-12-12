<!--
Sync Impact Report
- Version: (template) → 1.0.0
- Ratified: first constitution, drawn from CLAUDE.md and docs/SPEC.md §11.
- Principles added: I–VIII (all new).
- Sections added: Spec-driven workflow, Governance.
- Templates: plan-template.md "Constitution Check" reads this file as is (no edit
  needed); spec-template.md and tasks-template.md unchanged, the storyboard rule
  is enforced through principle III and the workflow section below.
- Follow-up: none.
-->

# Metadatarr Constitution

Metadatarr audits a Plex Media Server's metadata, links each item to TMDB and
helps fix what is missing. These principles bind every feature spec, plan and
task list made with Spec Kit (`/speckit-*`) and every change made without it.
`CLAUDE.md` holds the day-to-day commands and conventions; where the two differ,
this constitution wins and `CLAUDE.md` is corrected.

## Core Principles

### I. One product spec, kept current

`docs/SPEC.md` is the single source of truth for how Metadatarr behaves.
A feature spec (`specs/<issue>-<slug>/spec.md`) describes one change; it does not
replace the product spec. Before a feature is merged, every decision it settled
is written into `docs/SPEC.md` (the right section, with the issue number), so a
reader never needs the feature folder to know how the product works.
A plan that contradicts `docs/SPEC.md` must either change the spec in the same
PR, on purpose and said so, or change the plan.

### II. Issue first, one branch, one squash commit

Every change, however small, starts from a GitHub issue (Feature or Bug
template). A feature folder is numbered after its issue: `specs/<issue>-<slug>/`
(give `/speckit-specify` the folder: `SPECIFY_FEATURE_DIRECTORY=specs/<issue>-<slug>`). Branches follow
`<type>/<issue>-<slug>`. Commits and PR titles follow Conventional Commits
(`feat`, `fix`, `perf`, `refactor`, `docs`, `test`, `build`, `ci`, `chore`,
`revert`), the PR body contains `Closes #<issue>`, CI is green before merging,
and PRs are squash-merged. Nobody pushes to `main` or rewrites its history.
Versions are never edited by hand: semantic-release derives them.

### III. Storyboard before any UI change (NON-NEGOTIABLE)

Any change a user can see in the web UI (`web/`) is first shown to the
maintainer as a storyboard: mockups or screenshots of each screen and state
the change touches (empty, loading, error, success, narrow and wide), with the
flow between them. No UI code is written until the maintainer has approved
the storyboard.

- `/speckit-specify` lists the screens the change touches and marks the spec
  "Storyboard: pending".
- `/speckit-plan` names where the storyboard lives (mockups in the feature
  folder or linked from the issue) and its Constitution Check fails while the
  storyboard is not approved.
- `/speckit-tasks` puts "Make the storyboard" and "Storyboard approved by the
  maintainer" first; every UI implementation task depends on them.
- `/speckit-implement` stops before the first UI task if the approval is not
  recorded (a link to the approving comment, or the maintainer's word in the
  spec's Clarifications).

Server-only changes (API, scanner, store) need no storyboard unless they change
what a screen shows.

### IV. Plex is written only on an explicit user action

Metadatarr writes to Plex only from the routes `CLAUDE.md` lists, each after an
explicit user action (an Apply, a confirmed batch, a confirmed delete). Scans,
the background sync measure and drafts are read-only. AI calls also follow an
explicit click and never run during a scan. A spec that needs a new kind of
write says so in its own requirement, names the user action that triggers it
and its confirmation, and is not implemented without an issue that asks for it.

### V. Tested with fakes, then tried for real

Automated tests never call real services: they use the fakes (`plextest`,
`tmdbtest`, `fanarttest`, `aitest`, `opensubtitlestest`, `webhooktest`).
Go tests are table-driven; API tests use `httptest`. A new check is one entry
in `checks.Catalog` with at least one pass and one fail case in the shared
fixtures `internal/checks/testdata/shared/checks.json`, which the iOS app runs
too, so a change to a check or to the score updates those fixtures and the
spec §8 table. Every change is then tried by hand in the running app, on the
real Metadatarr server first and on the dev harness only as a fallback, staying
read-only unless a write is the point and asking before any write to Plex or any
call that costs money or quota. The PR's "How it was tested" says which.

### VI. Open source: no secrets, no personal data

This repository is public. No real names, emails, tokens, API keys, server
names or addresses, or titles from a real library go into code, specs,
fixtures, screenshots or storyboards: use placeholders and made-up data.
Secrets are held as `secret.String`, never logged, never returned by the API,
and redacted in errors.

### VII. Tiny, self-contained image

The image stays `FROM scratch`, under 25 MB, with `CGO_ENABLED=0` and a pure-Go
SQLite driver. Anything the container needs at runtime is in the Go binary.
The standard library comes first; every new dependency (Go or npm) is justified
in the PR and in the plan's Complexity Tracking.

### VIII. Gentle with external APIs, safe by default

TMDB, fanart.tv, OpenRouter and OpenSubtitles calls are throttled, retry
429/5xx with backoff and are cached. Settings come from `METADATARR_` env vars
(env wins and makes the setting read-only) and are declared in
`settings.Definitions`. Schema changes are new migrations; released
migrations are never edited. New API routes require a session unless the
spec says why they must be public.

## Spec-driven workflow

Use the Spec Kit flow for `feat` work and for any change to Plex writes,
checks or scoring, or the UI. Small fixes, docs and chores may go straight
from issue to code, still under principles II–VIII.

1. Issue exists (principle II).
2. `/speckit-specify SPECIFY_FEATURE_DIRECTORY=specs/<issue>-<slug> <what the
   issue asks>`: writes `spec.md` there (what and why, no implementation).
3. `/speckit-clarify` when anything is ambiguous; answers are recorded in the
   spec.
4. UI change: storyboard made and approved (principle III).
5. `/speckit-plan`: `plan.md`, `research.md`, `data-model.md`, `contracts/`,
   `quickstart.md`, with the Constitution Check filled in.
6. `/speckit-tasks`, then `/speckit-analyze` for consistency.
7. `/speckit-implement` on the issue's branch; the feature folder and the
   `docs/SPEC.md` update ship in the same PR as the code.

## Governance

This constitution supersedes other practice in this repository. Amending it
takes an issue and a PR approved by the maintainer; `/speckit-constitution`
proposes the edit and its Sync Impact Report. Versions follow semver: MAJOR
when a principle is removed or redefined, MINOR when one is added or widened,
PATCH for wording. Every review checks the change against these principles;
a deviation is written down in the plan's Complexity Tracking with its reason.
`CLAUDE.md` and `docs/SPEC.md` §11 are kept in step with this file.

**Version**: 1.0.0 | **Ratified**: 2026-12-12 | **Last Amended**: 2026-12-12
