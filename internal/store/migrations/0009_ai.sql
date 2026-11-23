-- AI assist (OpenRouter). Model list of the configured endpoint, cached 24 h.
CREATE TABLE ai_models (
    base_url   TEXT PRIMARY KEY,
    models     TEXT NOT NULL DEFAULT '[]',  -- [{id, name, context_length, pricing, architecture}]
    fetched_at TEXT NOT NULL
);

-- Text drafts, so reopening an item doesn't pay twice. basis is how the draft
-- was made: translation (from TMDB's text in another language), web or metadata.
CREATE TABLE ai_drafts (
    rating_key  TEXT NOT NULL REFERENCES items (rating_key) ON DELETE CASCADE,
    field       TEXT NOT NULL,               -- summary | tagline | title
    lang        TEXT NOT NULL,               -- target language (ISO 639-1)
    basis       TEXT NOT NULL,
    text        TEXT NOT NULL DEFAULT '',
    not_found   INTEGER NOT NULL DEFAULT 0,  -- the model found nothing reliable
    source_lang TEXT NOT NULL DEFAULT '',
    model       TEXT NOT NULL DEFAULT '',
    citations   TEXT NOT NULL DEFAULT '[]',  -- [{title, url}]
    cost        REAL NOT NULL DEFAULT 0,     -- USD, as reported by OpenRouter
    created_at  TEXT NOT NULL,
    PRIMARY KEY (rating_key, field, lang, basis)
);
