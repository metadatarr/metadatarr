-- The reference track a sync check was scored against (#131): language and kind.
ALTER TABLE subtitle_sync ADD COLUMN reference_lang TEXT NOT NULL DEFAULT '';
ALTER TABLE subtitle_sync ADD COLUMN reference_kind TEXT NOT NULL DEFAULT '';
