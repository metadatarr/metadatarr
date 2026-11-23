-- Logos made by an AI image model from a reference image (a logo to redraw
-- larger or in another language, or the poster), as transparent PNGs. Kept
-- until applied or deleted (at most a few per item).
CREATE TABLE ai_logos (
    id            TEXT PRIMARY KEY,           -- random hex
    rating_key    TEXT NOT NULL REFERENCES items (rating_key) ON DELETE CASCADE,
    mode          TEXT NOT NULL,              -- upscale | translate | poster
    text          TEXT NOT NULL DEFAULT '',   -- the logo text (translate, poster)
    source        TEXT NOT NULL,              -- the reference: plex | tmdb | fanart
    source_width  INTEGER NOT NULL,
    source_height INTEGER NOT NULL,
    width         INTEGER NOT NULL,
    height        INTEGER NOT NULL,
    model         TEXT NOT NULL,
    cost          REAL NOT NULL DEFAULT 0,    -- USD, as reported by OpenRouter
    png           BLOB NOT NULL,
    created_at    TEXT NOT NULL
);
CREATE INDEX ai_logos_item ON ai_logos (rating_key, created_at);
