-- Batch fix of missing subtitles (#38): one job at a time. Its prepare phase
-- (OpenSubtitles.com candidates, aligned into studio drafts) only reads from
-- Plex; drafts are uploaded later, on an explicit click.
CREATE TABLE subtitle_batch (
    id           INTEGER PRIMARY KEY CHECK (id = 1),
    state        TEXT NOT NULL,              -- running, paused (quota), done
    paused_until TEXT NOT NULL DEFAULT '',   -- RFC 3339, while paused
    started_at   TEXT NOT NULL
);

CREATE TABLE subtitle_batch_items (
    rating_key TEXT PRIMARY KEY REFERENCES items (rating_key) ON DELETE CASCADE,
    position   INTEGER NOT NULL,
    lang       TEXT NOT NULL,
    status     TEXT NOT NULL DEFAULT 'pending', -- pending, ready, poor, skipped
    reason     TEXT NOT NULL DEFAULT '',
    draft_id   TEXT NOT NULL DEFAULT '',        -- best draft so far
    release    TEXT NOT NULL DEFAULT '',
    score      INTEGER NOT NULL DEFAULT 0,
    tried      INTEGER NOT NULL DEFAULT 0       -- candidates downloaded (resumes after a pause)
);
