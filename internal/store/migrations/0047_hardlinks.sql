-- Files without a hard link (#287). Metadatarr only reads the files' link
-- counts; nothing is written to the disk or to Plex.

-- The library folders Plex lists, refreshed at each check.
CREATE TABLE media_folders (
    library_key TEXT NOT NULL,
    library     TEXT NOT NULL DEFAULT '',  -- the library's title
    path        TEXT NOT NULL,
    checked_at  TEXT NOT NULL DEFAULT '',  -- last check of its files
    PRIMARY KEY (library_key, path)
);

-- The last check of each file of a movie or episode.
CREATE TABLE file_links (
    rating_key TEXT NOT NULL REFERENCES items (rating_key) ON DELETE CASCADE,
    path       TEXT NOT NULL,
    size       INTEGER NOT NULL DEFAULT 0,
    links      INTEGER NOT NULL DEFAULT 0,
    state      TEXT NOT NULL,  -- unlinked | linked | missing | unchecked
    PRIMARY KEY (rating_key, path)
);

-- "No link needed": kept for that item and that exact file (path and size).
CREATE TABLE link_ignored (
    rating_key TEXT NOT NULL REFERENCES items (rating_key) ON DELETE CASCADE,
    path       TEXT NOT NULL,
    size       INTEGER NOT NULL,
    ignored_at TEXT NOT NULL,
    PRIMARY KEY (rating_key, path, size)
);
