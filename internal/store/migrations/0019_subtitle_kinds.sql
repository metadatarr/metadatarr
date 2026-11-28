-- Languages of each item's full (not forced) subtitle tracks, by kind (#131):
-- embedded in the media file, or external (sidecar, downloaded or uploaded).
ALTER TABLE items ADD COLUMN subtitle_embedded TEXT NOT NULL DEFAULT '[]';
ALTER TABLE items ADD COLUMN subtitle_external TEXT NOT NULL DEFAULT '[]';
