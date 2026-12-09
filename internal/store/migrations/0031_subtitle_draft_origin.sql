-- Where a track Metadatarr wrote came from (#100): who wrote it to Plex
-- ("you": the save route; "ai_checks": Download with AI checks, no review),
-- its AI checks score (-1: none) and when you marked it checked ('' = not yet).
ALTER TABLE subtitle_drafts ADD COLUMN written_by TEXT NOT NULL DEFAULT '';
ALTER TABLE subtitle_drafts ADD COLUMN ai_score INTEGER NOT NULL DEFAULT -1;
ALTER TABLE subtitle_drafts ADD COLUMN checked_at TEXT NOT NULL DEFAULT '';
-- Tracks saved before: you saved them.
UPDATE subtitle_drafts SET written_by = 'you' WHERE saved_at <> '';
