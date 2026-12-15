# Feature: AI translation presets per show (#180)

**Status**: storyboard drawn (canvas page 14, boards 14a–14f), waiting for the maintainer's approval. No code before it.

## Why

AI translation settings are global: one model per step, one reasoning level per
step, one review scope. The user wants to spend as little as possible on some
shows and more on others for better quality, without changing the global
settings before every job and back again.

## What

- **14a Presets in Settings.** Settings › AI assist › Subtitle translation lists
  named presets as cards: price per episode (batch), models, reasoning, review,
  escalate, and which shows use it. Actions: New, Edit, Duplicate, Make default,
  Delete (not the default, and not one in use without picking a replacement).
  A "Shows with their own preset" box lists assigned shows with a picker each.
- **14b A preset** holds:
  - per step (prepare, translate, review, escalate): model (or Off) and reasoning
    (default, none, low, medium, high), today's `ai_model_subtitle_*` and
    `ai_reasoning_subtitle_*` values;
  - what the review reads, `ai_subtitle_review_scope`: nothing (review model
    `off`) / doubtful lines (`doubtful`: missing, untranslated, glossary term not
    used, reading speed over 20 cps; no rewording or condensing for style) /
    flagged lines and 1 in 20 (`flagged`) / every line, with the script (`all`);
  - escalate on or off (off = `ai_model_subtitle_escalate` `off`);
  - Batch API on or off (`ai_subtitle_batch`).
  The editor shows the cost per episode, batch and at once, and the first
  episode of a season's extra for the bible, from the calibrated estimate.
  "Try in the lab" runs presets side by side (the lab takes a preset as a mix).
- **Starting presets**: on first start, three presets are created.
  **Balanced** = today's settings as they are (Saver mix or the user's own models),
  and it is the default, so nothing changes for a user who never opens presets.
  **Low cost** = one cheap model for every step, reasoning none, no review, no escalate (~$0.01 an episode at once).
  **Best quality** = a strong model for every step, reasoning medium, every line
  reviewed, escalate on.
- **14c A show or a film picks its preset** on its item page (Overview tab), or
  from Settings. Seasons and episodes have none of their own: they take their
  show's. An item with no preset uses the default. Changing it changes no
  existing subtitle; it applies from the next translation.
- **14d The AI translation plan** groups the items by preset (by show), each
  group with its preset picker, a one-line summary and its cost; a change there
  is for this job only ("· this job only"). The total cost is the sum.
  The "Review every one before Plex" box and the 85 gate are unchanged.
- **14e The job** stores, per item, the preset's name and its values at Start.
  The job page shows a chip per row and a summary per preset; a chip opens the
  values it ran with. Editing a preset later doesn't change a started job;
  Retry reuses the stored values.
- **14f** Phone (375 px): cards stack, the show box is full width, the plan is a
  bottom sheet with one card per group.

## Out of scope

- A preset per library or per season (a library default can come later).
- Presets for Find subtitles, AI check or PGS reading (other job kinds).
- The AI checks gate `subtitle_ai_checks_min`: stays one global setting.

## How

- Table `ai_presets(id, name, is_default, values JSON, created_at, updated_at)`
  (new migration); `values` holds the setting keys above, so the pipeline reads
  a preset exactly as it reads the settings today (one resolver: preset value,
  else the global setting, else its default).
- Table `item_ai_presets(rating_key, preset_id)` for shows and films (keyed by
  the show's rating key; an episode resolves through its grandparent).
- The migration seeds Balanced from the current settings, plus Low cost and Best
  quality, and marks Balanced default. Env vars still win: a setting set by env
  is read-only in every preset and the editor says so.
- `ai_jobs.preset` JSON: name + values at Start.
- API: `GET/POST /api/ai/presets`, `PUT/DELETE /api/ai/presets/{id}`,
  `PUT /api/items/{key}/ai-preset`; `GET …/subtitles/translate` (estimate) and
  `POST …/subtitles/translate` take `preset` (id) to override.
- UI: settings page section, ItemDetailView (show/film Overview), PlanSheet
  (translate mode groups), job page rows.

## Dependencies

The review-cost change (sibling work) adds the value `doubtful` to
`ai_subtitle_review_scope` (its new default) and no new key: condensing for style
is simply not part of `doubtful`. A preset's values are exactly these keys:
`ai_subtitle_mix`, `ai_model_subtitle_{prepare,translate,review,escalate}`,
`ai_reasoning_subtitle_{prepare,translate,review,escalate}`,
`ai_subtitle_review_scope`, `ai_subtitle_batch`.

## Constitution check

No new Plex write: the auto-write gate and review queue are unchanged. Costs are
shown before Start (the plan is the confirmation). One migration, seeded so
behaviour is unchanged until the user assigns a preset. Storyboard first
(principle III). No new dependency.
