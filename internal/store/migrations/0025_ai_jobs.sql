-- AI subtitle translation jobs (#40): a translation runs in steps (prepare,
-- translate, checks, review, escalate), now or through OpenRouter's Batch API,
-- and every request is kept with its tokens and cost.

CREATE TABLE ai_jobs (
    id           INTEGER PRIMARY KEY,
    kind         TEXT    NOT NULL,
    rating_key   TEXT    NOT NULL REFERENCES items (rating_key) ON DELETE CASCADE,
    reference_id INTEGER NOT NULL,
    lang         TEXT    NOT NULL,
    mode         TEXT    NOT NULL,              -- now | batch
    state        TEXT    NOT NULL,              -- running | ready | failed | cancelled
    step         TEXT    NOT NULL,              -- prepare | translate | review | escalate | ready
    title        TEXT    NOT NULL,
    steps        TEXT    NOT NULL,              -- {"translate": {"model": "…", "reasoning": "none"}, …}
    input        TEXT    NOT NULL,              -- the work and the texts to translate (no timing but durations)
    payload      TEXT    NOT NULL DEFAULT '{}', -- what the caller needs to make the draft
    bible        TEXT    NOT NULL DEFAULT '',
    texts        TEXT    NOT NULL DEFAULT '[]', -- the translation so far
    flags        TEXT    NOT NULL DEFAULT '[]', -- the Go checks' findings
    corrections  TEXT    NOT NULL DEFAULT '[]',
    log          TEXT    NOT NULL DEFAULT '[]',
    estimate     REAL    NOT NULL DEFAULT 0,
    error        TEXT    NOT NULL DEFAULT '',
    draft_id     TEXT    NOT NULL DEFAULT '',
    created_at   TEXT    NOT NULL,
    updated_at   TEXT    NOT NULL
);
CREATE INDEX ai_jobs_state ON ai_jobs (state);

-- One model request of a job (a chunk of a step; a retry is a new row).
CREATE TABLE ai_job_requests (
    id                 INTEGER PRIMARY KEY,
    job_id             INTEGER NOT NULL REFERENCES ai_jobs (id) ON DELETE CASCADE,
    step               TEXT    NOT NULL,
    chunk              INTEGER NOT NULL,
    attempt            INTEGER NOT NULL DEFAULT 1,
    nums               TEXT    NOT NULL DEFAULT '[]', -- the cue numbers it must answer
    model              TEXT    NOT NULL,
    reasoning          TEXT    NOT NULL DEFAULT '',
    max_tokens         INTEGER NOT NULL DEFAULT 0,
    state              TEXT    NOT NULL,              -- pending | submitted | done | failed
    batch_id           TEXT    NOT NULL DEFAULT '',
    user               TEXT    NOT NULL,              -- the message after the shared prefix
    answer             TEXT    NOT NULL DEFAULT '',
    prompt_tokens      INTEGER NOT NULL DEFAULT 0,
    cached_tokens      INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens      INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens   INTEGER NOT NULL DEFAULT 0,
    est_cost           REAL    NOT NULL DEFAULT 0,    -- tokens × the model's listed prices
    cost               REAL    NOT NULL DEFAULT 0,    -- reported (now), or the batch's cost shared pro rata
    error              TEXT    NOT NULL DEFAULT '',
    created_at         TEXT    NOT NULL,
    finished_at        TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX ai_job_requests_job ON ai_job_requests (job_id, step, chunk);
CREATE INDEX ai_job_requests_state ON ai_job_requests (state, batch_id);

-- An OpenRouter batch (one model, requests of any jobs at one step).
CREATE TABLE ai_batches (
    id           TEXT PRIMARY KEY,
    model        TEXT    NOT NULL,
    state        TEXT    NOT NULL,
    provider     TEXT    NOT NULL DEFAULT '',
    requests     INTEGER NOT NULL,
    cost         REAL    NOT NULL DEFAULT 0,
    submitted_at TEXT    NOT NULL,
    finished_at  TEXT    NOT NULL DEFAULT ''
);

-- A translation bible (characters, address, glossary), reused by the
-- episodes of a show: key is "show:<rating key>" or "item:<rating key>".
CREATE TABLE ai_bibles (
    key        TEXT NOT NULL,
    lang       TEXT NOT NULL,
    model      TEXT NOT NULL,
    bible      TEXT NOT NULL,
    job_id     INTEGER NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (key, lang, model)
);
