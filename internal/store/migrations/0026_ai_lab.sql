-- Translation lab (#42): 1 to 4 variants (models and reasoning per step) of
-- an AI translation tried on the same sample of an item's reference; each
-- variant is a job of kind subtitle_lab.

CREATE TABLE ai_lab_runs (
    id           INTEGER PRIMARY KEY,
    rating_key   TEXT    NOT NULL REFERENCES items (rating_key) ON DELETE CASCADE,
    title        TEXT    NOT NULL,
    reference_id INTEGER NOT NULL,
    lang         TEXT    NOT NULL,
    cue_from     INTEGER NOT NULL,              -- the sample, 1-based, in the cues sent
    cue_to       INTEGER NOT NULL,
    cues_total   INTEGER NOT NULL,
    human_id     INTEGER NOT NULL DEFAULT 0,    -- the target-language track scored against (0: none)
    mode         TEXT    NOT NULL,              -- now | batch
    new_bible    INTEGER NOT NULL DEFAULT 0,
    source       TEXT    NOT NULL,              -- the sample's source cues
    human        TEXT    NOT NULL DEFAULT '[]', -- per sample cue, the human subtitle's aligned text ('' = none)
    variants     TEXT    NOT NULL,              -- [{"name", "steps", "job_id", "estimate"}]
    created_at   TEXT    NOT NULL
);
