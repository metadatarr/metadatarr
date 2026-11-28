-- TV episodes (#7): stored as items of type 'episode' whose parent is the
-- season; season_index holds the season number, episode_index the episode's.
ALTER TABLE items ADD COLUMN episode_index INTEGER NOT NULL DEFAULT 0;

-- A season's TMDB episodes, cached with the season:
-- [{number, air_date, still_path, translations: [{lang, region, title, overview}]}]
ALTER TABLE tmdb_entities ADD COLUMN episodes TEXT NOT NULL DEFAULT '[]';

-- Episodes are linked through their season (kind 'episode'): the TMDB
-- episode number, 0 for other kinds.
ALTER TABLE tmdb_links ADD COLUMN episode_number INTEGER NOT NULL DEFAULT 0;

-- Seasons cached before this migration have no episodes: expire them so the
-- next scan fetches them again.
UPDATE tmdb_entities SET fetched_at = '' WHERE kind = 'season';
