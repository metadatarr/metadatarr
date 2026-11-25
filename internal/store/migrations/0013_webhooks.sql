-- Plex webhook (#9): the secret in the webhook URL, and the last event received
-- (shown on the settings page so the user can tell Plex reaches Metadatarr).
CREATE TABLE webhook_config (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    secret        TEXT NOT NULL,
    last_event    TEXT NOT NULL DEFAULT '',
    last_event_at TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL
);
