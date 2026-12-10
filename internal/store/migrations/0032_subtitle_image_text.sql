-- The text of an image subtitle track (PGS) read by an AI vision model (#104),
-- per media part (its key holds the file's changestamp) and track: its lines
-- with a "sure" flag each, and the caption pictures, numbered as the lines.
CREATE TABLE subtitle_image_text (
    part_key    TEXT NOT NULL,
    track_index INTEGER NOT NULL,
    lang        TEXT NOT NULL,
    model       TEXT NOT NULL,
    cost        REAL NOT NULL DEFAULT 0,
    lines       TEXT NOT NULL, -- JSON [{"start","end","text","sure","fixed"}]
    read_at     TEXT NOT NULL,
    PRIMARY KEY (part_key, track_index)
);
CREATE TABLE subtitle_image_pictures (
    part_key    TEXT NOT NULL,
    track_index INTEGER NOT NULL,
    n           INTEGER NOT NULL,
    png         BLOB NOT NULL,
    PRIMARY KEY (part_key, track_index, n)
);
