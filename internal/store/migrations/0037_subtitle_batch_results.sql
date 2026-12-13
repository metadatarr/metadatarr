-- Find subtitles search results (#174, storyboard 13a-13b): what each row is
-- doing now, how it was searched, and every result it got with what happened
-- to it (JSON list of subtitles.BatchResult). Kept until the list is cleared.
ALTER TABLE subtitle_batch_items ADD COLUMN step TEXT NOT NULL DEFAULT '';
ALTER TABLE subtitle_batch_items ADD COLUMN searched TEXT NOT NULL DEFAULT '';
ALTER TABLE subtitle_batch_items ADD COLUMN results TEXT NOT NULL DEFAULT '[]';
