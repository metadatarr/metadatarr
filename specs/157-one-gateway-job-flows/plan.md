# Implementation Plan: One gateway per item, one flow per job (#157)

## Constitution Check

- Storyboard first: page 10 approved by the maintainer 2026-12-13. ✔
- Plex writes: none added. The same routes write (save, AI checks 85+, bulk
  apply); the AI check job never writes. ✔
- Gentle with external APIs and money: the translation's AI check is one small
  request; the AI check job shows its cost before Start. ✔
- Checks and scoring: the AI checks score formula is unchanged, now applied to
  translations too (spec §8); the shared check fixtures are untouched. ✔

## Delivery (one PR each, merged in order)

1. #158 One score formula: `scoreTranslation` (sync + `aiCheckOf`), stored in
   `subtitle_drafts.ai_score`; `ai.Job.ChecksScore` removed.
2. One subtitle list: `/subtitles` gains the All tracks table's states as
   filter chips; rows open the item page; `/subtitles/all` redirects.
3. Item page gateway: the studio page becomes a `SubtitleStudio` component in
   a Subtitles tab of `ItemDetailView`; old routes redirect.
4. Jobs of 4 kinds: a `batch` record per run (kind, items, steps) shown by
   `/jobs` and `/jobs/{id}`; bulk and the Find subtitles run become kinds;
   per-item translations grouped under their batch.
5. ✦ AI check job.
