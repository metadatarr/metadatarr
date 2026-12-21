# Inventory: what the app can do before the redesign

Everything a user can reach in v0.66 (acceptance A1 of the spec). A step ticks
the lines it moved to a rebuilt screen; step 9 checks that no line is left.
The number is the build step that owns the line.

## Frame and account (1, 8)

- [x] 1 · Sign in with Plex, blocked-popup link, choose the Plex server
- [x] 1 · Go to every section; skip link; running jobs count, "?" when unknown
- [x] 1 · Back to the previous page by name, at the same scroll position
- [x] 1 · Light or dark theme, remembered (now in Settings)
- [x] 1 · Version, "What's new" (opens by itself once per version), GitHub link
- [x] 1 · Sign out

## Overview (3)

- [x] Server name and state; items without a logo, and how many can be fixed
- [x] Scan all, scan one library, progress by phase, failed or warned scan, "Refresh status" when the status cannot be read
- [x] Libraries: health, item counts, language, last scan, top failing checks linking to the filtered list

## Lists (2)

Library page:

- [x] Language used by the checks: override, set, back to the library's
- [x] Types: films, shows, seasons, episodes, collections
- [x] Filters: TMDB link state, score range, failing check, missing logo, title search
- [x] Sort (added, title, score, both ways); pages of 100; state in the URL and remembered per library
- [x] Per check result of each row, low-resolution warning, sharper image marker; Plex and TMDB links
- [x] Select rows, the whole page; batch: confirm TMDB match, best logo, best poster, best backdrop, AI text of a field (asks first)

Missing logos:

- [x] Filters: library, type, title, bucket (in language, other language, none, not linked)
- [x] Logos per item, light or dark ground, preview full size, apply to Plex after a confirmation, match link

Subtitles:

- [x] States with counts: all, needs attention, no subtitle, out of sync, not measured, score too low, forced only, in progress, waiting for review, in sync, validated, no reference, ignored
- [x] Filters: library, audio language, title or show; share in sync
- [x] Shows open on seasons and episodes, status bar per show, several versions of a file
- [x] Select rows, a range with Shift; Find subtitles…, Translate with AI…, Check with AI…, Re-check, Delete external subtitles…
- [x] Ignore a show or movie (asks first, undo), stop ignoring; rows skipped by the audio setting
- [x] Import a season's subtitle files; re-check running in the background; link to the last Find subtitles run

## Item page (4)

- [x] Film, show, season, episode, collection; breadcrumb; links to Plex, TMDB, IMDb, TVDB, fanart.tv
- [x] TMDB match: state, candidates, search by title and year, link, reset to automatic
- [x] Images: poster, background, logo, square art; missing, too small, "Use the suggestion"
- [x] Image chooser: language groups, show all, full size, preview over background or square art, use in Plex
- [x] AI logos: sharper, translated, designed from the poster; cost; list, preview, delete, use
- [x] Text: edit title, sort title, original title, year, tagline, summary; TMDB text beside it, "Use TMDB"
- [x] AI text: draft, without web search, regenerate, undo, sources, cost
- [x] Checks with their result and weight, link to the settings; score
- [x] Seasons with missing episodes, episodes with score and failing checks
- [x] AI translation preset of a show or film
- [x] Subtitles needed or ignored, with the reason

## Batch metadata and Review (5)

- [x] Batch: preparing, tick or untick rows, AI cost, stop, clear, write after a confirmation, result per row
- [x] Review queue: downloads then translations, one at a time, count of applied and rejected, previous, skip
- [x] Draft review: file facts, sync, AI score, lines to check with reasons, edit a line, OK as is, undo, whole file, find a line
- [x] AI check of the draft, "check and fix" with price, undo all AI fixes
- [x] Validate, validate anyway below the limit, reject, download .srt, job log link

## Getting subtitles (6)

- [x] Find subtitles: source (Plex or OpenSubtitles.com), review or write good matches from the minimum score, quota left
- [x] 8 · Find subtitles run: state per item, results found and tried, try this one, search by hand, resume, retry skipped, stop, clear
- [x] Translation plan: preset per show, price per item, price again, spending limit, start when priced, write or review, discard
- [x] From the audio (one item): track, preset, limit, send every one to Review
- [x] Search by hand: automatic or typed (title, season, episode), candidates with match hints, try this one
- [x] Upload a file; write by hand; import season files (conflicts, language, replace or keep, retry, translate next)

## Subtitle tab and editor (6, 7)

- [x] 6 · Track used for timing: choose, file versions, copy file name
- [x] 6 · Tracks in Plex with score and origin; keep "checked by me", mark as validated, Plex sync, delete from Plex
- [x] 6 · Image subtitles: read the text with AI (price), lines to look at, fix a line, download, translate from it
- [x] 7 · Drafts: open, discard, download, save to Plex (forced, hearing impaired, select it), confirmation under the limit
- [x] 7 · Sync view: zoom, pan, drag a line, fix a drifting part, watch this moment
- [x] 7 · Lines: edit text and times, split, merge, add, delete, shift all, snap, undo, redo, reset (aligned, original), re-align
- [x] 7 · Filters: all, warnings, errors, five at random; "is it the right film?" AI check
- [x] 7 · Clip dialog: moments to check, watch again, shift by 0.5 s, looks right, previous, skip

## Jobs (8)

- [x] Kinds and states as filters, spend of the month, balance; select failed jobs and retry
- [x] Translation job: steps, cost, requests and batches, provider delay, corrections, log, cancel, retry, open draft
- [x] Translation group: steps, presets, items, priced plan; AI check job: score per item, find a better file, stop, clear

## Settings (8)

- [ ] Plex webhook: address, copy, last event, new secret
- [ ] TMDB, fanart.tv (two keys), OpenSubtitles.com, OpenRouter: save, test, remove, "set by the environment"
- [ ] AI: model per use, web search, batch prices, refresh the model list, replaced-model notice, subtitle steps and reasoning
- [ ] AI presets: create, edit, duplicate, default, delete, give a show a preset; listen and correct models
- [ ] Translation lab: sample, variants, estimate, run, compare, use a variant
- [ ] Subtitles: sync limit, minimum score to write, languages skipped by audio, download source
- [ ] Checks: on or off, weight, minimum sizes, restore defaults
- [ ] Log level
