-- Plex libraries (movie and show sections only).
CREATE TABLE libraries (
    key        TEXT PRIMARY KEY,
    uuid       TEXT NOT NULL DEFAULT '',
    title      TEXT NOT NULL,
    type       TEXT NOT NULL,              -- movie | show
    language   TEXT NOT NULL DEFAULT '',   -- library metadata language, e.g. fr-FR
    agent      TEXT NOT NULL DEFAULT '',
    scanned_at TEXT                        -- last successful scan
);

-- Snapshot of Plex items. JSON columns hold arrays of strings.
CREATE TABLE items (
    rating_key           TEXT PRIMARY KEY,
    library_key          TEXT NOT NULL REFERENCES libraries (key) ON DELETE CASCADE,
    parent_key           TEXT NOT NULL DEFAULT '',  -- show rating key, for seasons
    type                 TEXT NOT NULL,             -- movie | show | season | collection
    guid                 TEXT NOT NULL DEFAULT '',
    title                TEXT NOT NULL DEFAULT '',
    original_title       TEXT NOT NULL DEFAULT '',
    sort_title           TEXT NOT NULL DEFAULT '',
    summary              TEXT NOT NULL DEFAULT '',
    tagline              TEXT NOT NULL DEFAULT '',
    year                 INTEGER NOT NULL DEFAULT 0,
    originally_available TEXT NOT NULL DEFAULT '',
    content_rating       TEXT NOT NULL DEFAULT '',
    studio               TEXT NOT NULL DEFAULT '',
    season_index         INTEGER NOT NULL DEFAULT 0,
    thumb                TEXT NOT NULL DEFAULT '',
    art                  TEXT NOT NULL DEFAULT '',
    genres               TEXT NOT NULL DEFAULT '[]',
    guids                TEXT NOT NULL DEFAULT '[]',  -- e.g. ["tmdb://603","imdb://tt0133093"]
    images               TEXT NOT NULL DEFAULT '[]',  -- image types, e.g. ["coverPoster","clearLogo"]
    audio_languages      TEXT NOT NULL DEFAULT '[]',
    subtitle_languages   TEXT NOT NULL DEFAULT '[]',
    plex_added_at        INTEGER NOT NULL DEFAULT 0,
    plex_updated_at      INTEGER NOT NULL DEFAULT 0,
    scan_id              INTEGER NOT NULL,
    scanned_at           TEXT NOT NULL
);
CREATE INDEX items_library_type ON items (library_key, type);
CREATE INDEX items_parent ON items (parent_key);

-- Scan jobs and their progress.
CREATE TABLE scans (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    library_key TEXT NOT NULL DEFAULT '',  -- '' = all libraries
    status      TEXT NOT NULL,             -- running | completed | failed | cancelled
    total       INTEGER NOT NULL DEFAULT 0,
    done        INTEGER NOT NULL DEFAULT 0,
    error       TEXT NOT NULL DEFAULT '',
    started_at  TEXT NOT NULL,
    finished_at TEXT
);
