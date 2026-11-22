-- Link between a Plex item and a TMDB entity.
CREATE TABLE tmdb_links (
    rating_key    TEXT PRIMARY KEY REFERENCES items (rating_key) ON DELETE CASCADE,
    status        TEXT NOT NULL,                -- linked | suggested | unmatched
    source        TEXT NOT NULL,                -- guid | find | search | parent | manual
    tmdb_kind     TEXT NOT NULL DEFAULT '',     -- movie | tv | season | collection
    tmdb_id       INTEGER NOT NULL DEFAULT 0,
    season_number INTEGER NOT NULL DEFAULT -1,
    candidates    TEXT NOT NULL DEFAULT '[]',   -- JSON search results when suggested
    updated_at    TEXT NOT NULL
);
CREATE INDEX tmdb_links_status ON tmdb_links (status);

-- Cached TMDB entities (details, images, translations).
CREATE TABLE tmdb_entities (
    kind              TEXT NOT NULL,
    tmdb_id           INTEGER NOT NULL,
    season_number     INTEGER NOT NULL DEFAULT -1,
    title             TEXT NOT NULL DEFAULT '',
    original_title    TEXT NOT NULL DEFAULT '',
    original_language TEXT NOT NULL DEFAULT '',
    year              INTEGER NOT NULL DEFAULT 0,
    images            TEXT NOT NULL DEFAULT '[]',  -- [{type, file_path, lang, width, height, vote}]
    translations      TEXT NOT NULL DEFAULT '[]',  -- [{lang, region, title, overview, tagline}]
    fetched_at        TEXT NOT NULL,
    PRIMARY KEY (kind, tmdb_id, season_number)
);

-- Scans now have phases (plex, then tmdb) and an informational message.
ALTER TABLE scans ADD COLUMN phase TEXT NOT NULL DEFAULT 'plex';
ALTER TABLE scans ADD COLUMN message TEXT NOT NULL DEFAULT '';
