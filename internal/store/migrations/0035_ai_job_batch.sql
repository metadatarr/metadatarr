-- AI translations started together from one plan are one job on the Jobs page (#157):
-- they share a batch id (empty: a job of its own, a batch of 1).
ALTER TABLE ai_jobs ADD COLUMN batch TEXT NOT NULL DEFAULT '';
CREATE INDEX ai_jobs_batch ON ai_jobs (batch) WHERE batch <> '';
