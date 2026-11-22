-- Single-row Plex configuration: this instance's client identifier, the admin
-- account (the one that selected the server) and the selected server.
CREATE TABLE plex_config (
    id             INTEGER PRIMARY KEY CHECK (id = 1),
    client_id      TEXT NOT NULL,
    admin_uuid     TEXT NOT NULL DEFAULT '',
    admin_username TEXT NOT NULL DEFAULT '',
    server_id      TEXT NOT NULL DEFAULT '',
    server_name    TEXT NOT NULL DEFAULT '',
    server_url     TEXT NOT NULL DEFAULT '',
    server_token   TEXT NOT NULL DEFAULT '',
    server_version TEXT NOT NULL DEFAULT '',
    updated_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

-- UI sessions. Only the SHA-256 of the cookie value is stored.
CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,
    user_uuid  TEXT NOT NULL,
    username   TEXT NOT NULL,
    thumb      TEXT NOT NULL DEFAULT '',
    plex_token TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX sessions_expires_at ON sessions (expires_at);
