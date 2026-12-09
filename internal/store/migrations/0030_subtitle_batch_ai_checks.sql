-- Download with AI checks (#94, spec §8 "AI checks score"): the batch's mode
-- ("manual": every file waits for review; "ai_checks": a file scoring 85 or
-- more is written to Plex with no review, item status "written") and each
-- item's AI check (ai_score -1: not checked).
ALTER TABLE subtitle_batch ADD COLUMN mode TEXT NOT NULL DEFAULT 'manual';
ALTER TABLE subtitle_batch_items ADD COLUMN ai_score INTEGER NOT NULL DEFAULT -1;
ALTER TABLE subtitle_batch_items ADD COLUMN ai_verdict TEXT NOT NULL DEFAULT '';
ALTER TABLE subtitle_batch_items ADD COLUMN ai_reason TEXT NOT NULL DEFAULT '';
