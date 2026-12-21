-- The batch action from the lists (#59), kept so a restart resumes it (#233):
-- one job at a time, each row written down as it is prepared and applied.
--
-- state: preparing | ready | applying | done.
CREATE TABLE bulk_jobs (
    id         INTEGER PRIMARY KEY,
    action     TEXT NOT NULL,
    field      TEXT NOT NULL DEFAULT '',
    state      TEXT NOT NULL,
    cost       REAL NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL
);

-- status: pending | ready | skipped | applied | failed. method, path and body
-- are the item's write route replayed on Apply; queued marks the rows the
-- user's "Write to Plex" checked, so an interrupted apply carries on with them.
CREATE TABLE bulk_items (
    job_id     INTEGER NOT NULL REFERENCES bulk_jobs (id) ON DELETE CASCADE,
    pos        INTEGER NOT NULL,
    rating_key TEXT NOT NULL,
    title      TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL,
    reason     TEXT NOT NULL DEFAULT '',
    before     TEXT NOT NULL DEFAULT '',
    after      TEXT NOT NULL DEFAULT '',
    image      INTEGER NOT NULL DEFAULT 0,
    method     TEXT NOT NULL DEFAULT '',
    path       TEXT NOT NULL DEFAULT '',
    body       TEXT NOT NULL DEFAULT '',
    queued     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (job_id, pos)
);
