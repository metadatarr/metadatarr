-- Batch fix of missing subtitles (#65): where candidates come from. "plex":
-- Plex's own search; Plex downloads each one onto the item, a result in sync
-- stays there (item status "kept"), the others are deleted again.
ALTER TABLE subtitle_batch ADD COLUMN source TEXT NOT NULL DEFAULT 'opensubtitles';
