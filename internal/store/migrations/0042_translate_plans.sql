-- The AI translation plan kept on the server (#222): the first step of the
-- job, priced in the background so it survives a closed page.
--
-- ref_reads: the reference a plan priced (the cues of the item's reference
-- track for a target language), kept so pricing again (another preset, a new
-- plan, Start) does not read Plex again. Dropped when the item's reference
-- stream changes, or after 30 days.
CREATE TABLE ref_reads (
    rating_key TEXT NOT NULL,
    lang       TEXT NOT NULL,
    stream_id  INTEGER NOT NULL,
    cues       TEXT NOT NULL,
    read_at    TEXT NOT NULL,
    PRIMARY KEY (rating_key, lang)
);

-- translate_plans: one plan; its id is the batch id of the jobs it starts.
-- state: pricing | priced | starting | started. sig identifies the selection
-- (language + sorted items) so the same selection reopens the same plan.
CREATE TABLE translate_plans (
    id         TEXT PRIMARY KEY,
    lang       TEXT NOT NULL,
    sig        TEXT NOT NULL,
    state      TEXT NOT NULL,
    overrides  TEXT NOT NULL DEFAULT '{}', -- show or film key -> preset id, for this job only
    start_opts TEXT NOT NULL DEFAULT '',   -- the Start asked: review_all, read_pgs, limit
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    priced_at  TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX translate_plans_state ON translate_plans (state);

-- status: pending | priced | pgs | skipped | started | failed.
CREATE TABLE translate_plan_items (
    plan_id    TEXT NOT NULL,
    rating_key TEXT NOT NULL,
    pos        INTEGER NOT NULL,
    label      TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL DEFAULT 'pending',
    result     TEXT NOT NULL DEFAULT '', -- the price, or why it is left out
    error      TEXT NOT NULL DEFAULT '', -- why it did not start
    PRIMARY KEY (plan_id, rating_key)
);
