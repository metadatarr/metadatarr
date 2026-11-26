-- Subtitle sync checks (#105): the target-language external subtitle of a
-- movie scored against its reference track, as is and after auto-alignment.
-- One row per item, replaced by each check (on a click in the Subtitles page).
CREATE TABLE subtitle_sync (
    rating_key    TEXT PRIMARY KEY REFERENCES items (rating_key) ON DELETE CASCADE,
    lang          TEXT NOT NULL,              -- target language checked
    status        TEXT NOT NULL,              -- checked | missing | not_external | no_reference | error
    stream_id     INTEGER NOT NULL DEFAULT 0, -- the target-language track checked
    stream_title  TEXT NOT NULL DEFAULT '',
    reference_id  INTEGER NOT NULL DEFAULT 0,
    score         INTEGER NOT NULL DEFAULT 0, -- sync quality as is (0-100)
    aligned_score INTEGER NOT NULL DEFAULT 0, -- after auto-alignment
    fit           TEXT NOT NULL DEFAULT '',   -- the alignment, e.g. "+2.4 s"
    checked_at    TEXT NOT NULL
);
