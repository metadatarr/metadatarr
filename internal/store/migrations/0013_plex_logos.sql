-- Logos Plex itself offers for an item without one (#51), as listed by
-- GET /library/metadata/{key}/clearLogos: [{key, ratingKey, thumb, provider, selected}].
-- Filled by the next scan, for movies, shows and collections without a clearLogo.
ALTER TABLE items ADD COLUMN plex_logos TEXT NOT NULL DEFAULT '[]';
