-- fanart.tv entity of a Plex item (movies by TMDB/IMDb ID, shows by TVDB ID).
CREATE TABLE fanart_links (
    rating_key  TEXT PRIMARY KEY REFERENCES items (rating_key) ON DELETE CASCADE,
    kind        TEXT NOT NULL,               -- movie | tv
    fanart_id   TEXT NOT NULL,
    via_tmdb_id INTEGER NOT NULL DEFAULT 0,  -- TMDB show the TVDB ID was resolved through, 0 if none
    updated_at  TEXT NOT NULL
);

-- Cached fanart.tv entities. found = 0 caches a "not found on fanart.tv".
CREATE TABLE fanart_entities (
    kind       TEXT NOT NULL,
    fanart_id  TEXT NOT NULL,
    found      INTEGER NOT NULL DEFAULT 1,
    name       TEXT NOT NULL DEFAULT '',
    images     TEXT NOT NULL DEFAULT '[]',   -- [{type, id, url, lang, likes, width, height}]
    fetched_at TEXT NOT NULL,
    PRIMARY KEY (kind, fanart_id)
);
