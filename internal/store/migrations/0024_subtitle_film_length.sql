-- Subtitle studio (#37): a draft with no reference to time against is checked
-- against the film's length instead (ms, from Plex; 0 = unknown).
ALTER TABLE subtitle_drafts ADD COLUMN film_ms INTEGER NOT NULL DEFAULT 0;
