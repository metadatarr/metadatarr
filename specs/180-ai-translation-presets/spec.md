# Feature: AI translation presets per show (#180)

**Status**: storyboard (canvas page 14, boards 14a–14f) approved by the maintainer on 2026-12-15; built.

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

- Table `ai_presets(id, name, is_default, steps JSON, batch)` (migration 0038):
  `steps` is the job's own format (`{step: {model, reasoning, scope}}`, a step
  with no model is off), so a job started with a preset stores exactly its values
  (`ai_jobs.steps`) and the preset's name (`ai_jobs.preset`).
- Table `ai_item_presets(rating_key, preset_id, title, type)` for shows and films;
  an episode or season resolves to its show. No row: the default preset.
- The starting presets are made on first use (`EnsurePresets`); Balanced takes the
  steps the settings give (`Config.steps()`) and `ai_subtitle_batch`.
- `PresetSteps` overrides the settings' step models, reasoning and review scope
  with the preset's (no Saver mix) and runs the usual fallback for models no
  longer listed. `EstimatePreset` prices a 600-cue episode with and without a
  bible, with the calibration.
- API: `GET/POST /api/ai/presets`, `PUT/DELETE /api/ai/presets/{id}`,
  `GET/PUT /api/items/{key}/ai-preset`; the translate estimate and start take
  `preset` (the plan's choice) and answer the preset used.
- UI: `/settings/presets` (14a, 14b; Settings → AI links to it instead of the
  step pickers), `AIPresetBox` on a show's or film's page (14c), PlanSheet groups
  (14d), the AI translation job page's preset chips (14e). Every view stacks at 375 px (14f).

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
