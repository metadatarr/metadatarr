-- AI translation presets (#180): named sets of step models, reasoning, review
-- scope and Batch API, one of them the default; a show or a film can be given
-- one (its episodes use the show's). A job keeps the name of the preset it ran
-- with; its steps column already holds the values at Start.
CREATE TABLE ai_presets (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE,
    is_default INTEGER NOT NULL DEFAULT 0,
    steps      TEXT    NOT NULL,
    batch      INTEGER NOT NULL DEFAULT 1,
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL
);

CREATE TABLE ai_item_presets (
    rating_key TEXT    PRIMARY KEY,
    preset_id  INTEGER NOT NULL REFERENCES ai_presets (id) ON DELETE CASCADE,
    title      TEXT    NOT NULL DEFAULT '',
    type       TEXT    NOT NULL DEFAULT ''
);

ALTER TABLE ai_jobs ADD COLUMN preset TEXT NOT NULL DEFAULT '';
