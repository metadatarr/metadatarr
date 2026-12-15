-- What OpenRouter said of a batch at the worker's last poll (#199), shown on the
-- job pages: when it was checked, its answered and failed request counts, when
-- the answered count last grew (a slow provider shows no progress), when it expires.
ALTER TABLE ai_batches ADD COLUMN checked_at TEXT NOT NULL DEFAULT '';
ALTER TABLE ai_batches ADD COLUMN progress_at TEXT NOT NULL DEFAULT '';
ALTER TABLE ai_batches ADD COLUMN done_requests INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ai_batches ADD COLUMN failed_requests INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ai_batches ADD COLUMN expires_at TEXT NOT NULL DEFAULT '';
