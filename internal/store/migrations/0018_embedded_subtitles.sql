-- Text subtitle tracks read out of the media files (#110), per part key
-- (which holds the part's changestamp, so a replaced file is read again)
-- and track position in the file.
CREATE TABLE embedded_subtitles (
    part_key    TEXT NOT NULL,
    track_index INTEGER NOT NULL,
    cues        TEXT NOT NULL, -- [subtitles.Cue]
    read_at     TEXT NOT NULL,
    PRIMARY KEY (part_key, track_index)
);
