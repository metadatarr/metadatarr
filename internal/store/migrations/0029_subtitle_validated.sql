-- Subtitle validation without a reference (#73).

-- Movies and shows cached before 0022 have no character names: refetched by
-- the next scan's TMDB phase (the right-film check reads them).
UPDATE tmdb_entities SET fetched_at = '' WHERE kind IN ('movie', 'tv') AND season_number = -1 AND characters = '[]';

-- An item's target-language subtitle validated without a reference track:
-- automatically (Plex sync + character names) or by hand. It holds for that
-- track only: another stream id (a new file) is not validated.
CREATE TABLE subtitle_validated (
    rating_key   TEXT PRIMARY KEY REFERENCES items (rating_key) ON DELETE CASCADE,
    lang         TEXT    NOT NULL,
    stream_id    INTEGER NOT NULL,
    source       TEXT    NOT NULL, -- auto | manual
    validated_at TEXT    NOT NULL
);
