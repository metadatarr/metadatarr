-- Importing a season's subtitle files (#253). The parsed files and the user's
-- choices are kept as JSON until the upload is done (dropped after 24 h).
-- state: preview | uploading | done.
CREATE TABLE subtitle_imports (
    id         TEXT PRIMARY KEY,
    scope_key  TEXT NOT NULL,
    state      TEXT NOT NULL,
    data       TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

-- The imported track an episode uses as its reference in a language, read
-- before the usual ranking ("Add alongside").
CREATE TABLE subtitle_reference_prefs (
    rating_key TEXT NOT NULL,
    lang       TEXT NOT NULL,
    stream_id  INTEGER NOT NULL,
    PRIMARY KEY (rating_key, lang)
);
