-- The reference track's codec (#67): text (srt, ass, ...) or PGS, timing only.
ALTER TABLE subtitle_sync ADD COLUMN reference_codec TEXT NOT NULL DEFAULT '';
-- Measured again in the background (read-only): records the codec, and an
-- item with only PGS subtitles now has a reference.
DELETE FROM subtitle_sync;
