# Research: subtitles through the Plex API (#105)

> Status: **verified on a real server (PMS 1.43.5, 2026-11-26)**, except the
> refresh test; embedded tracks through `Range` verified 2026-11-27 (#110). See
> [Probe results](#probe-results-pms-143511079). Next: update spec §7 / §8.

Goal of #105: make the subtitle studio work **without disk access** to the media.
That means reading the reference track, identifying the release, and saving
the result, all through the Plex Media Server API.

## Sources

- **python-plexapi 4.18.3** (`plexapi/video.py`: `uploadSubtitles`,
  `searchSubtitles`, `downloadSubtitles`, `removeSubtitles`; `plexapi/media.py`:
  `SubtitleStream`, `MediaPart.setSelectedSubtitleStream`).
- **Plex's official PMS API description** ([developer.plex.tv/pms](https://developer.plex.tv/pms/)),
  read through the SDK generated from it, `@lukehagar/plexjs` 0.43.0
  (Speakeasy): operations `addSubtitles`, `getStream`, `deleteStream`,
  `setStreamOffset`, `getMediaPart`, `getStreamLevels`/`getStreamLoudness`,
  `detectVoiceActivity`, `transcodeSubtitles`, `getPartIndex`/`getImageFromBif`.
  The generated SDK has mistakes (it sends `addSubtitles` as a `GET` with no
  body), so treat it as a list of routes and parameters, not as exact behaviour.

## Findings

### 1. Upload a subtitle: `POST /library/metadata/{ratingKey}/subtitles` ✅ exists

| Parameter (query) | Source | Meaning |
|---|---|---|
| `title` | plexapi, spec | stream title shown in Plex (plexapi sends the file name) |
| `format` | plexapi, spec | `srt`, `ass`, `ssa`, `vtt`, `smi` (plexapi sends the file extension) |
| `language` | spec | language code; plexapi doesn't send it, so check whether Plex guesses it from `title` |
| `forced`, `hearingImpaired` | spec | `0` / `1` |
| `mediaItemID` | spec | the `Media` id, for items with several versions |
| `url` | spec | "the URL of the subtitle. If not provided, the contents of the subtitle must be in the post body" |

- The **file is the request body** (raw bytes, not multipart). plexapi sends
  `Accept: text/plain, */*`.
- The `url` variant would make Plex download the file from Metadatarr. That
  needs a network path from Plex to Metadatarr and a URL Plex can reach, so
  **the body upload is preferred**. The Plex webhooks have the same network
  requirement, and they are optional.
- **Where the file goes:** `removeSubtitles` says *"If the subtitle file is
  located inside video directory it will be deleted. Files outside of video
  directory are not affected."* That suggests uploads are stored in Plex's own
  data folder, not next to the media. **To verify:** whether the uploaded
  stream survives an item refresh and "Refresh all metadata", and whether it
  gets `key` (sidecar-like) or not.
- **Response:** not documented. Re-read the item (`/library/metadata/{key}`)
  and take the new subtitle stream (an id that wasn't there before).

### 2. Delete it: `DELETE /library/streams/{streamId}[.{ext}]` ✅ exists

Official description: *"Only applies to downloaded subtitle streams or a sidecar
subtitle when media deletion is enabled."* plexapi calls `DELETE` on the
stream's `key` (`/library/streams/{id}`). **To verify:** that this removes an
**uploaded** stream, and whether it needs "Allow media deletion" turned on.
Embedded streams can't be deleted.

### 3. Read the reference track

- **Sidecar and downloaded streams:** `GET /library/streams/{streamId}.{ext}`
  ✅, with `format` (convert the text subtitle, e.g. `srt`) and `encoding`
  (e.g. `utf-8`). So ASS/VTT and non-UTF-8 files can be normalised by Plex.
- **Embedded streams** (inside the MKV/MP4): `getStream` is described for
  sidecar streams, and embedded streams usually have no `key` in the item's
  XML. There are three ways to read them, all **without disk access**, in
  order of preference:
  1. **`GET /library/streams/{id}.srt?format=srt`** anyway. Cheap if Plex
     serves embedded streams there (the probe tests it).
  2. **The subtitle-only transcoder**, `GET /video/:/transcode/universal/subtitles`
     ("Only transcode subtitle streams"). This is how a player gets a text
     subtitle as a separate file while playing the video directly, so it is
     the most likely route. Parameters: `path=/library/metadata/{key}`,
     `mediaIndex`, `partIndex`, `subtitles=sidecar` (*"the selected subtitle
     should be provided as a sidecar"*), `protocol=http`, a `session`, and
     `X-Plex-Client-Profile-Name=Generic`. The output format (SRT or WebVTT)
     depends on the client profile.
     - Catch: it works on **the part's selected subtitle**, and the operation
       has no `subtitleStreamID`. So it may need
       `PUT /library/parts/{id}?subtitleStreamID={id}&allParts=1` first, and
       then a restore of the previous selection. That selection is the token
       owner's preferred subtitle for the item: a small write, visible to
       that user while it lasts. The probe tests both, with and without
       selecting.
     - Stop the session afterwards (`/video/:/transcode/universal/stop?session=`).
  3. **Read the file through Plex** (`/library/parts/{id}/{changestamp}/{file}`
     with HTTP `Range`, see 4) and extract the text track in pure Go:
     - **MP4/MOV** (`tx3g` / `mov_text`): the `moov` sample tables give the
       exact offset of every subtitle sample, so it takes a few small range
       reads. Cheap.
     - **Matroska** (SRT / ASS / WebVTT blocks): subtitle blocks are spread
       over the whole file between the video and audio. If the `Cues` index
       has entries for the subtitle track, only those clusters are read.
       Otherwise the whole file goes over the network (e.g. 2–60 GB) with
       `download=1`, which Plex serves at a lower priority than playback.
       Cache the result per part and `changestamp`, so it is done once.
- Image subtitles (PGS, VobSub) remain out of scope (no OCR). For them,
  Plex's voice-activity sync (finding 5) is the only reference.

### 4. Read file bytes (release hash): `GET /library/parts/{partId}/{changestamp}/{filename}` ✅ exists

It is the Part's `key` (*"Get a media part for streaming or download"*,
`download=1` lowers its bandwidth priority below playback). **To verify:**
`Range` requests (`206 Partial Content`). If they work, the OpenSubtitles hash
(file size + 64-bit sum of the first and last 64 KB) is two small range
requests, and no mount is needed. The size is also in the Part's `size`.

### 5. Plex's own sync data: a big opportunity 🔎

- A subtitle stream has `canAutoSync`: *"If true then the server can attempt to
  automatically sync the subtitle timestamps with the video."* A `Media` has
  `hasVoiceActivity`.
- `GET /library/streams/{id}.{ext}?autoAdjustSubtitle=1`: *"Whether the
  server should attempt to automatically adjust the subtitle timestamps to
  match the media"*. The transcoder's version says it uses **Voice Activity
  Data**.
- `PUT /library/metadata/{key}/voiceActivity?force=&manual=` starts voice
  detection for an item. It also runs as a Butler task
  (`ButlerTaskGenerateVoiceActivity`).
- `GET /library/streams/{audioStreamId}/levels?subsample=N` (JSON) /
  `/loudness` (text): the audio's **loudness in dB every 100 ms**, once
  loudness analysis has run.

What this means for #105:
- **Sync to the audio without FFmpeg:** Plex has done the voice analysis.
  Fetching a candidate with `autoAdjustSubtitle=1` gives "Plex's sync" as a
  second opinion next to our subtitle-to-subtitle alignment. When there is no
  text reference (image subtitles only), it is the only option.
- **The studio timeline can show the soundtrack** (loudness every 100 ms) as a
  waveform lane under the reference and proposed lanes. The user can see where
  people speak.
- **To verify:** that `autoAdjustSubtitle` works on an uploaded or downloaded
  stream, and what `levels` returns (it may be empty until the analysis has run).

### 6. Plex's own subtitle search: a free candidate source ✅ exists

- `GET /library/metadata/{key}/subtitles?language=fr&hearingImpaired=0&forced=0`
  lists on-demand subtitles (OpenSubtitles through Plex's servers), with
  `providerTitle`, `score` (downloads), `perfectMatch` and `sourceKey`.
- `PUT /library/metadata/{key}/subtitles?key={stream key}` downloads one onto
  the item (asynchronously).
- This needs **no OpenSubtitles key in Metadatarr**. The flow could be:
  Plex search → Plex downloads → Metadatarr reads it (finding 3), aligns it,
  the user edits it, then Metadatarr uploads the result (finding 1) and deletes
  Plex's raw download (finding 2). **To verify:** the download quota, and
  whether `perfectMatch` means a hash match.

### 7. Other useful routes

- `PUT /library/streams/{id}.{ext}?offset={ms}`: a per-stream offset. The
  official note says it *"may not be respected by all clients"*, so don't use
  it to sync. Re-time the cues and upload the result instead.
- `PUT /library/parts/{partId}?subtitleStreamID={id}&allParts=1`: select the
  new subtitle as the item's default (optional, after saving).
- `GET /library/parts/{partId}/indexes/sd` and
  `/library/parts/{partId}/indexes/sd/{offsetMs}`: **BIF preview thumbnails**
  (when "Generate video preview thumbnails" is on), for the studio's frame
  preview under the playhead.

## Consequences for #105

1. **No disk access is realistic.** Upload, read (sidecar and downloaded
   streams), file bytes through `Range`, and a free candidate source all work
   (verified). Delete needs "Allow media deletion" on. Embedded tracks need a
   pure-Go demux through `Range`. The media mount stays only as an unplanned
   fallback.
2. **New Plex writes** for CLAUDE.md and spec §8: `POST …/subtitles` (upload),
   `DELETE /library/streams/{id}` (only streams Metadatarr uploaded, or Plex's
   raw download it replaced), and optionally `PUT …/subtitles?key=` (Plex
   download) and `PUT /library/parts/{id}?subtitleStreamID=`. Each one runs
   only on an explicit user action.
3. **Studio additions:** a "Plex sync (voice activity)" comparison, a
   loudness waveform lane, and BIF frame previews.
4. Metadatarr must record **which streams it uploaded** (stream id, item,
   language, source, draft id), so "Replace" and "Delete" only touch its own
   streams.

## Probe results (PMS 1.43.5.11079)

Runs on 2026-11-26, two MKV movies: one with embedded SRT/PGS tracks plus a
French sidecar (read-only, then `--write`), one with embedded ASS tracks only
(read-only).

- **Upload works, python-plexapi style only.** `POST
  /library/metadata/{key}/subtitles?title=<name>.fr.srt&format=srt` with the
  file as body: `200`. With all the documented parameters (`language`,
  `forced`, `hearingImpaired`, `mediaItemID`): **`500`**. Plex took the
  language from the `.fr` in `title`, kept `title` as the stream title
  (`metadatarr-probe.fr`), and listed it as `External`. Read back through its
  `key`, text and accents unchanged.
- **Plex selects the uploaded stream** as the item's subtitle. Metadatarr must
  restore the previous selection after an upload, unless the user wants the new one.
- **`DELETE /library/streams/{id}` returns `403`** when the server's "Allow
  media deletion" is off (`allowMediaDeletion=false`, the default). With it on:
  not tested yet. The studio must check this pref and explain it before offering
  "Replace" or "Delete".

- **Sidecar streams read fine.** `GET /library/streams/{id}.srt?format=srt&encoding=utf-8`
  and the stream's own `key` both return `200` with the SRT text. The
  `Content-Type` is `text/html`, so parse the body, don't trust the header.
- **Embedded streams are not served by `/library/streams/{id}`:** `501 Not
  Implemented` for embedded SRT, ASS and PGS alike. Route 1 is ruled out.
- **The subtitle-only transcoder returns `400`** for embedded streams, whether
  or not the stream is selected on the part first (selecting and restoring
  both return `200`). Tried `protocol=http`, `hls` and `dash` with the `Generic`
  and `Plex Web` profiles; `/decision` explains `http`: *"No conversion profile
  found for protocol http"*. Not tried: the exact requests Plex Web sends while
  playing. Unless those work, route 3 (demux through `Range`) is the way.
- **`Range` works:** `206` with `Content-Range` for the first and last 64 KB of
  a 33 GB part. So the OpenSubtitles hash, and route 3 (demux through Plex),
  work without disk access.
- **`levels`: `404`** on an item with no voice-activity analysis
  (`hasVoiceActivity` absent). `autoAdjustSubtitle=1` on a sidecar returned the
  same bytes. Both probably need the analysis to run first (`voiceActivity`, a write).
- **Plex's subtitle search works without extra setup:** 4 OpenSubtitles results
  for `fr`, with a `score`, no `perfectMatch` field. The probe read them with
  `jq`, so the JSON types were not recorded; Metadatarr decodes each field as a
  string, number or boolean (#118).
- Setup note: a Tailscale/router DNS that filters private answers hides the
  LAN `plex.direct` names; the probe then needs `PLEX_URL=http://<LAN IP>:32400`.

## To verify on a real server (the probe covers these)

- [x] Upload: all parameters `500`; `title=<name>.<lang>.srt&format=srt` `200`, and the new stream is selected
- [x] `language` guessed from `title` (`.fr`)
- [x] The uploaded stream can be read back (`/library/streams/{id}.srt`) unchanged
- [ ] The uploaded stream survives an item refresh
- [ ] `DELETE` removes it: `403` without "Allow media deletion"; with it on, removal from Plex Web worked, the API `DELETE` is untested
- [x] Embedded text streams through `/library/streams/{id}.srt?format=srt`: **no** (`501`)
- [x] Embedded text streams through the transcoder: **no** (`400`, selected or not), Plex Web's exact requests untested
- [x] Matroska files: does `Cues` index the subtitle track, so a demux through `Range` reads only those blocks? **Yes, on every file tried** (#110, below)
- [x] `Range` on the part URL returns `206`
- [x] `autoAdjustSubtitle=1` changes timings: only after the voice-activity analysis, on tracks marked `canAutoSync` (external ones); +7.5 s fixed, 4 min 34 s left unchanged (#114)
- [ ] `levels` returns data: still `404` after the voice-activity and loudness analyses (#114 dropped the lane)
- [x] Plex subtitle search returns candidates without extra setup
- [x] Plex version: 1.43.5.11079 for everything above

## Embedded text tracks through `Range` (#110, 2026-11-27)

Metadatarr's own demuxers (`internal/subtitles/mkv.go`, `mp4.go`) were run
through the subtitle sync check on every movie of a real library (PMS
1.43.5, 141 movies) instead of
`mkvinfo`:

- **Every MKV's `Cues` listed its text subtitle blocks**, with
  `CueRelativePosition`, so each cue is one small `Range` read (`CueRelativePosition`
  counts from the Cluster's data, after its header). No file needed the
  whole-file fallback. ffmpeg's muxer indexes subtitle blocks too.
- A track's position in the file is the stream's `index` in Plex's JSON
  (ffprobe order: `TrackEntry` order in Matroska, `trak` order in MP4).
- Reading two tracks (reference + target, ~1,500 cues each) took 5–19 s on
  the LAN, then ~0.2 s from the cache. 39 movies scored 77–99 %, with real
  offsets found (+7.9 s, +8.0 s) on tracks never readable before.
- The whole-file fallback, forced on a 21.7 GB MKV: `download=1` streamed at
  ~180 MB/s (about 2 minutes), 1,392 cues of an ASS track.
- No MP4 with a text track was in the library: `tx3g` is covered by a fixture
  only.
