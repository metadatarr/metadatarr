-- Per-library override of the target language ('' = use the library language).
ALTER TABLE libraries ADD COLUMN target_language TEXT NOT NULL DEFAULT '';

-- User configuration of the checks; checks without a row use their defaults.
CREATE TABLE check_config (
    check_id TEXT PRIMARY KEY,
    enabled  INTEGER NOT NULL,
    weight   INTEGER NOT NULL
);

-- Results of the enabled checks (pass/fail; not-applicable checks are absent).
CREATE TABLE item_checks (
    rating_key TEXT NOT NULL REFERENCES items (rating_key) ON DELETE CASCADE,
    check_id   TEXT NOT NULL,
    result     TEXT NOT NULL,  -- pass | fail
    PRIMARY KEY (rating_key, check_id)
);
CREATE INDEX item_checks_failing ON item_checks (check_id, result);

-- Weighted score per item (NULL when no enabled check applies).
CREATE TABLE item_health (
    rating_key  TEXT PRIMARY KEY REFERENCES items (rating_key) ON DELETE CASCADE,
    score       REAL,
    failed      INTEGER NOT NULL DEFAULT 0,
    computed_at TEXT NOT NULL
);
CREATE INDEX item_health_score ON item_health (score);
