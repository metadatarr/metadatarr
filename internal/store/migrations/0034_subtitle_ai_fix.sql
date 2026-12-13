-- The AI fix of a download's doubtful lines (#155): the changes it made, each
-- with the lines before and after (JSON list, '[]' = none), its cost and the
-- model ('' = never run). The Find subtitles batch runs it when ai_fix is set.
ALTER TABLE subtitle_drafts ADD COLUMN ai_fixes TEXT NOT NULL DEFAULT '[]';
ALTER TABLE subtitle_drafts ADD COLUMN ai_fix_cost REAL NOT NULL DEFAULT 0;
ALTER TABLE subtitle_drafts ADD COLUMN ai_fix_model TEXT NOT NULL DEFAULT '';
ALTER TABLE subtitle_batch ADD COLUMN ai_fix INTEGER NOT NULL DEFAULT 0;
