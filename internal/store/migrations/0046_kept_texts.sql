-- Texts the user keeps as they are (#285): a title or summary that is not in
-- the library language on purpose. The choice is for that exact text in that
-- language; a change of either drops it. Metadatarr only, nothing in Plex.
CREATE TABLE kept_texts (
    rating_key TEXT NOT NULL,
    field      TEXT NOT NULL, -- title | summary
    text       TEXT NOT NULL,
    lang       TEXT NOT NULL,
    kept_at    TEXT NOT NULL,
    PRIMARY KEY (rating_key, field)
);

-- "Fix N texts" is one row per text: the field it is for, and where the
-- proposed text comes from (tmdb | ai).
ALTER TABLE bulk_items ADD COLUMN field TEXT NOT NULL DEFAULT '';
ALTER TABLE bulk_items ADD COLUMN source TEXT NOT NULL DEFAULT '';
