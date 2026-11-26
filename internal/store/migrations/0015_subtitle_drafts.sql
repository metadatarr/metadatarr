-- Subtitle studio drafts (#105): a target-language subtitle being aligned and
-- edited against a reference track, kept until discarded so nothing is lost
-- on reload. Cue lists are JSON arrays of {"start","end","text"} (ms).
CREATE TABLE subtitle_drafts (
    id             TEXT PRIMARY KEY,           -- random hex
    rating_key     TEXT NOT NULL REFERENCES items (rating_key) ON DELETE CASCADE,
    lang           TEXT NOT NULL,              -- ISO 639-1 target language
    source         TEXT NOT NULL,              -- where it came from, e.g. the uploaded file name
    reference_id   INTEGER NOT NULL,           -- Plex stream id of the reference track
    reference      TEXT NOT NULL,              -- reference cues
    raw            TEXT NOT NULL,              -- candidate cues as received (before alignment)
    cues           TEXT NOT NULL,              -- current (aligned, edited) cues
    fit            TEXT NOT NULL,              -- subtitles.Fit of the last alignment
    plex_stream_id INTEGER NOT NULL DEFAULT 0, -- stream Metadatarr uploaded, 0 until saved
    saved_at       TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL,
    updated_at     TEXT NOT NULL
);
CREATE INDEX subtitle_drafts_item ON subtitle_drafts (rating_key, lang, updated_at);
