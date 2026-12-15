-- Ignored shows and movies for subtitles (#195): a show or a movie the user says
-- needs no subtitle. Its episodes follow their show, new ones too. Metadatarr only,
-- nothing is written to Plex.
CREATE TABLE subtitle_ignores (
    rating_key TEXT PRIMARY KEY,
    title      TEXT NOT NULL DEFAULT '',
    type       TEXT NOT NULL DEFAULT '',
    ignored_at TEXT NOT NULL
);
