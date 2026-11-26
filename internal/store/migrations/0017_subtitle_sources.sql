-- Subtitle studio sources (#108).
-- A draft made from Plex's own subtitle search keeps the stream Plex
-- downloaded (0 for other sources), so it can be deleted once saved (#113).
ALTER TABLE subtitle_drafts ADD COLUMN raw_stream_id INTEGER NOT NULL DEFAULT 0;

-- Cached OpenSubtitles.com searches, keyed by the encoded query string.
CREATE TABLE opensubtitles_searches (
    query      TEXT PRIMARY KEY,
    results    TEXT NOT NULL, -- [opensubtitles.Subtitle]
    fetched_at TEXT NOT NULL
);
