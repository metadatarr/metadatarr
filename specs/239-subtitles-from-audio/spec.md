# Feature Specification: Subtitles generated from the audio

**Issue**: #239 | **Created**: 2026-12-21 | **Status**: Draft, storyboard 19a–19e awaiting the maintainer's approval

**Decided by the maintainer (2026-12-21):** speech-to-text default = Whisper large v3 on OpenRouter; **one item at a time** (an action of the movie or episode page, never a list batch); an **LLM corrects the transcript with the work's context** (names, overview, cast) **before** it is translated.

## Why

A subtitle in the library's language is made today from something that is
already text: a downloaded file timed against a reference track, or an AI
translation of a reference track. Videos with **no readable reference** (no
subtitle at all, PGS pictures only, forced lines only) are a dead end: the list
calls them "No subtitle, no reference" and only a file picked by hand can be
added. Videos whose reference is incomplete or badly timed get a translation
with the same faults.

Every video has its audio. Speech-to-text models now give word timestamps as
accurate as a human subtitler's, for a few cents per hour of audio, through the
OpenRouter key Metadatarr already uses.

## What was measured (2026-12-21)

A 5-minute clip of a real sitcom episode (English audio), read through Plex's
transcoder as the clip player does, sent to seven models on OpenRouter's
`POST /api/v1/audio/transcriptions`. Each line start of the episode's human
subtitle (126 lines) was compared with the nearest word start.

| Model (OpenRouter id) | Price / hour of audio (charged) | Line start vs human: median, p90 | Notes |
|---|---|---|---|
| `openai/whisper-large-v3` | **$0.027** | 0.06 s, 0.22 s | per-segment confidence (`avg_logprob`, `no_speech_prob`, `compression_ratio`); invented "thank you" over crowd noise; one character name misspelt |
| `openai/whisper-large-v3-turbo` | $0.040 (list $0.012) | 0.06 s, 0.31 s | charged above its list price |
| `nvidia/parakeet-tdt-0.6b-v3` | $0.060 | 0.07 s, 0.22 s | no confidence |
| `nvidia/nemotron-3.5-transcribe` | $0.060 | 0.05 s, 0.20 s | no confidence |
| `mistralai/voxtral-mini-transcribe-3-0` | $0.210 | 0.17 s, 1.26 s | segment timestamps only |
| `elevenlabs/scribe-v2` | $0.220 | 0.06 s, 0.18 s | best text (names right), tags laughs and sounds |
| `google/gemini-3.5-transcribe` | $0.320 | 0.06 s, 0.24 s | token priced |

Timing is not what tells the models apart: all word-level models are within a
tenth of a second of the human lines. Text quality and price are. The clip's
timeline mapped exactly onto the film's: HLS segment *n* starts at *n* × 8 s.
Plex transcoded the 5 minutes in about 20 s (through Cloudflare), about 15×
real time, as MP3 stereo at 188 kbit/s (~7 MB per 5 minutes). The whole test
cost about $0.08.

**Correcting with context** (same clip, Whisper large v3 output, DeepSeek V4.1
Flash 1214, context = title, episode title, overview and the TMDB characters):

| Pass | Result | Cost (5 min of audio) |
|---|---|---|
| Names: the capitalised words heard mid-sentence (27) and the characters, "which are misheard names?" | fixed the one misheard main character name (2 changes) | $0.00001 |
| Every line, reasoning `none` | changed punctuation and spacing only, kept the wrong name | $0.0004 |
| Every line, reasoning `low` | fixed the name everywhere, dropped the lines invented over crowd noise | $0.0039 (12.5k reasoning tokens, 142 s) |
| Names given to Whisper as a `prompt` | name right, but lower agreement with the best model and charged 3× | $0.0078 |

A text-only LLM can't hear the audio, so it only fixes what context can fix:
names, terms, obvious mishearings, and non-dialogue. Sending names first, and
only the doubtful lines in full, keeps the step cheap.

**Cost per item** with Whisper large v3 (listening), the Correct step (names
+ doubtful lines, an estimate until measured in the build) and the Balanced
preset (translation, ~$0.004 for a 22-minute episode today):

| Item | Listen | ✦ Correct | Translate | Total |
|---|---|---|---|---|
| 22-minute episode | $0.010 | ~$0.003 | ~$0.004 | **~$0.017** |
| 45-minute episode | $0.020 | ~$0.006 | ~$0.007 | **~$0.033** |
| 2-hour film | $0.054 | ~$0.015 | ~$0.015 | **~$0.08** |

"Correct every line" (a preset option) costs about $0.017 per 22 minutes at
reasoning `low`. With Scribe v2 the listening part is 8× more.

## The approach

**Transcribe, correct with context, then translate, one item at a time.** The
audio becomes a new kind of reference for the existing **✦ AI translation**
job, as PGS pictures read by AI already are. No fifth job kind (#157: four
kinds, one gateway per item), and no list batch: it starts only from the movie
or episode page, as a job of one item.

1. **Listen** (new step): Metadatarr reads the chosen audio track of a version
   through Plex's transcoder, cuts it into chunks, sends them to the preset's
   speech-to-text model, and builds subtitle lines from the words.
2. **Speech checks** flag doubtful lines (below).
3. **✦ Correct**: an LLM gets the work's context (title, episode title,
   overview, TMDB cast and characters with guest stars, the season's bible when
   a sibling episode has one) and fixes the transcript: misheard names first
   (all of them, cheaply), then the doubtful lines (misheard words, lines that
   are not dialogue dropped). The result is the **audio-language subtitle**.
4. **Translate**: when the library's language differs from the audio's, the
   draft is the reference of today's pipeline (bible, translate, review,
   escalate). When they are the same (French audio, French library) there is
   nothing to translate.
5. **✦ AI checks** and **Write**, as today: 85 or more to Plex, the rest to
   Review. Both subtitles (audio language and library language) are scored and
   written the same way; the plan says which ones it makes.

Direct generation in the library's language by an audio LLM was rejected:
weaker timing, no line-level confidence, and it would bypass the presets,
bible and review that translations already have.

## User Scenarios

### US1: A film with no reference (P1)

The maintainer opens a film whose row says "No subtitle, no reference". The
Subtitles tab no longer stops at "Upload your own file / Find a subtitle…": it
offers **✦ From the audio…** first, with "English audio · 1 h 52 min ·
about $0.09". The plan sheet shows the steps (Listen · ✦ Correct · Translate ·
✦ AI checks · Write), the audio track, both outputs ticked ("French subtitle" and "English
subtitle, what is said"), the preset and the cost. Start. The job page shows
"Listen 34 / 112 min", then the translation steps. Both tracks reach Plex at
85 or more, marked "Made from the audio by AI".

### US3: Audio already in the library's language (P2)

A show with French audio (library in French) and no subtitle: the plan says
"French audio: the French subtitle is what is said, nothing to translate"
and shows only the Listen cost. The Correct step still runs (names,
doubtful lines).

### US4: Review a doubtful transcript (P1)

A draft scoring under 85 waits in Review. The review shows the lines the speech
checks flagged ("Not sure what is said", "Maybe noise, not speech",
"Repeated"), each with ▶ Watch this moment (#147): what was heard, the line
as the ✦ Correct step left it (with its reason, e.g. "name from the cast"),
and its French translation. Dropped lines are listed, with Keep. Validate · write to Plex, or Reject.

### US5: Pick the model per preset (P2)

Settings → AI → Presets gains a **Listen** row (speech-to-text model, price
per hour) and a **Correct** row (model, reasoning, scope: names and doubtful
lines, or every line). Seeded: Low cost and Balanced listen with Whisper large
v3 and correct names and doubtful lines; Best quality listens with Scribe v2
and corrects every line.

### US6: Phone (P2)

At 375 px the button, the plan sheet and the job's Listen box stack as the
other sheets do.

## Requirements

### Getting the audio

- **FR-001** The audio comes from Plex's universal transcoder over HLS (the
  clip player's session, #125/#148), from offset 0 to the end, with the
  lowest video size Plex accepts (to spare the server's CPU) and the chosen
  audio stream. Metadatarr demuxes the MPEG-TS segments in Go (new, no
  dependency, no ffmpeg) and keeps the MP3 or AAC frames as they are (no
  re-encoding). Time of segment *n* = *n* × the playlist's target duration.
  One item listens at a time; the transcode session is stopped at the end.
- **FR-002** The audio track is a choice in the plan: the version's audio
  tracks with language and channels, default the one in the item's original
  language (TMDB), else Plex's default. *Open point for the build, to settle
  first in a spike:* how Plex's transcoder takes a given audio stream without
  changing the user's selection (`audioStreamID` on the start request);
  if it can't, the selection is put back afterwards, as subtitle uploads do.
- **FR-003** Audio is cut into chunks of 5 minutes with a 3 s overlap, at
  segment boundaries (well under OpenRouter's 25 MB and 60 s per request).
  Words in the overlap are kept once (by time). Audio is held in memory or a
  temporary file only for the job and never stored.

### Listening

- **FR-004** `POST https://openrouter.ai/api/v1/audio/transcriptions`, JSON
  with base64 `input_audio` (`mp3` or `aac`), `language` = the audio track's
  language, `response_format: verbose_json`, `timestamp_granularities:
  ["segment","word"]` (segment only for a model that refuses words),
  temperature 0. Up to 4 chunks at once, retries on 429/5xx with backoff as
  the client does. Each call's `usage.cost` and duration are recorded like
  other AI calls (OpenRouter calls panel, #199). No Batch API for this step.
- **FR-005** Lines are built from the words: break at sentence ends, a pause
  over 0.7 s, or a speaker change; at most 2 lines of 42 characters, 1–7 s on
  screen, at most 20 characters per second (a faster line is split or
  flagged); a line ends at its last word + 0.2 s, never over the next.
- **FR-006** The transcript is kept as a draft of the item in the audio's
  language, with its origin ("audio", the model, the audio stream), so a
  second translation (another language, another preset) does not listen again.

### Correcting with context

- **FR-006a** Context for the step, built by Metadatarr (no Plex write): the
  title, year, episode and season numbers and titles, TMDB overview, the cast
  with character names (series cast, the episode's guest stars), and the names
  of the season's bible (#130) when a sibling episode has one.
- **FR-006b** **Names**: the capitalised words heard mid-sentence and the
  context's names go in one small request ("which heard words are misheard
  names?", JSON map); Metadatarr applies the map to every line, whole words
  only.
- **FR-006c** **Lines**: the doubtful lines (speech checks), each with 2 lines
  before and after, go to the preset's correct model with the context and
  the rules (keep the words as said, no rewording or translation; fix
  misheard words and names; drop a line that is not dialogue); answer JSON
  `{"fix":[{"n","text","why"}],"drop":[n]}`. Scope "every line" (preset)
  sends the whole transcript in chunks, as Translate does. Timing never
  changes; a fixed line keeps its words' times.
- **FR-006d** Each change is kept on the draft (heard text, new text, why) for
  the review; the step's cost is a line of the plan and of the job's
  OpenRouter calls, and is calibrated like the other steps.

### Checks and score

- **FR-007** **Speech checks** flag a line when: a segment's `no_speech_prob`
  is over 0.6 or its `avg_logprob` under −1.0 (models that give them);
  `compression_ratio` over 2.4 or the same text repeated over consecutive
  lines (a model looping); a known filler phrase alone over silence or noise
  ("Thank you.", "Subtitles by …"); over 20 characters per second. Song lyrics
  are marked as lyrics, as in translations today, not flagged.
- **FR-008** The **timing part** of the AI checks score (#84, #158) for a
  subtitle made from the audio is the share of its lines no speech check
  flagged and the Correct step did not have to change beyond names, in %. The **AI part** is the AI check's confidence: for the
  audio-language subtitle, the check reads the usual 3 × 10 lines with the
  title, overview and cast names and judges whether they read as this
  title's dialogue (`ok`, `partial`, `wrong`); for the translation, today's
  match check against the transcript. Score = their mean, `partial` caps it
  at 84: one formula everywhere, the same 85 minimum
  (`subtitle_ai_checks_min`).
- **FR-009** A draft made from the audio is never measured against another
  subtitle for its sync score (its timing comes from the audio). When the item
  also has a readable reference, its sync to it is shown for information only.

### Plan, cost, job

- **FR-010** The item's plan sheet prices it as: the audio
  track's duration × the preset's listen model price per second (OpenRouter
  models API, `pricing.prompt`; token-priced models from their measured
  calls), plus the Correct estimate (names: one small call;
  lines: the doubtful share, 15 % until calibrated, with 2 lines of context
  each, or every line), plus the translation estimate on an expected line count (the
  show's other episodes' average lines per minute, else 12 per minute). All three
  are corrected by calibration from charged costs, as translations are. Start shows a limit (estimate + 25 %); the job stops
  before a step that would go over it and waits in Jobs.
- **FR-011** `GET …/subtitles/translate?source=audio&audio_stream=` prices
  one item and `POST …/subtitles/translate` starts it with `"source":
  "audio"`, `"audio_stream"` and `"outputs": ["target", "audio"]`. The list's
  plans (#222) and the selection bar do **not** offer the audio: a list plan
  still skips items with no reference.
- **FR-012** The AI translation job gains the steps **✦ Listen** ("34 / 112
  min", cost so far) and **✦ Correct** ("names: 3 fixed · lines: 48 / 72")
  between Plan and Translate, absent for a job from a subtitle track. One such
  job runs at a time; another waits in line. Translate is skipped when the audio's language
  is the library's. Jobs list and job pages are otherwise unchanged; the row's
  step reads "Listen".
- **FR-013** Migration: `ai_jobs` gains `source`, `audio_stream_id`,
  `audio_lang`, `transcript_draft_id`, `outputs`; drafts gain origin `audio`
  and the model; presets gain `ai_model_subtitle_listen`,
  `ai_model_subtitle_correct`, `ai_reasoning_subtitle_correct`,
  `ai_subtitle_correct_scope` (seeded presets updated if unedited, as #186
  did).

### Plex writes

- **FR-014** Writes happen only after the plan's Start (the confirmation) and
  through the existing save route (#119): each subtitle made (audio language,
  library language) scoring 85 or more is uploaded as the item's own track,
  Plex's subtitle selection is put back, the item is read again; the others
  wait in Review. "Send every one to Review instead" stays. The track shows
  "Made from the audio by AI" with its model and score. CLAUDE.md's list of
  Plex writes and docs/SPEC.md §8 are updated.
- **FR-015** Reading audio through the transcoder is not a library write. No
  AI call and no Plex write before Start; audio, subtitle text and keys are
  never logged.

### UI

- **FR-016** Item page, Subtitles tab: **✦ From the audio…** in the top bar,
  next to Find subtitles… and ✦ Translate with AI…, when the version has an
  audio track. Without a readable reference it comes first, with one line
  ("No subtitle to translate: Metadatarr can listen to the English audio").
- **FR-017** The Subtitles list is unchanged: no batch from the audio.
- **FR-018** Settings → AI → Presets: a Listen row (model picker filtered to
  transcription models, price per hour) and a Correct row (model, reasoning,
  scope).

## Out of scope

- Making subtitles from the audio for a selection or a whole show (a list
  batch): one item at a time only (maintainer, 2026-12-21).
- An audio LLM that both hears and corrects (the Correct step is text only).

- Speaker names, sound descriptions (SDH) and karaoke lyrics as separate tracks.
- A self-hosted speech-to-text server (an OpenAI-compatible base URL could be
  added later; Whisper on OpenRouter costs $0.027 per hour).
- Listening without Plex (reading the file directly): AC-3, E-AC-3 and DTS
  would need a decoder in the image.
- Re-timing an existing subtitle against the audio (a later use of the same
  transcript).

## Risks

- **Plex load**: each item is a full transcode (video at the smallest size).
  Measured ~15× real time; one item at a time.
- **Audio stream choice** on items with several audio tracks (FR-002 spike).
- **Invented lines** over music and noise (seen in the test): speech checks
  and the AI check send those to Review; the 85 gate holds.
- **Names** misheard by the speech model: the Correct step fixes them from the
  cast; a name not in TMDB (a place, a minor character) may stay wrong.
- **Correct rewording**: the model may "improve" lines; the rules forbid it,
  and each change is shown in Review with its reason.
- **Prices**: a model can be charged above its list price (Whisper turbo
  was): estimates use measured cost per second once known.
- **Privacy**: the audio leaves the server for OpenRouter and its provider, as
  subtitle text already does; the plan says so.

## Storyboard

Canvas "Metadatarr docker storyboards", page **19 Subtitles from the audio**:
19a item page without a reference, 19b plan sheet for one film (Listen ·
Correct · Translate), 19c the job page (Listen and Correct steps), 19d Review
of a subtitle made from the audio (heard → corrected → French), 19e phone
375 px.
Titles and lines are made up.
