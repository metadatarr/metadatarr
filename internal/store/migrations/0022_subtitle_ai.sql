-- AI subtitle translation (#20).

-- Main character names of a movie or show (TMDB credits), top-billed first:
-- ["Jonas Kahnwald", ...]. Entities cached before this have none until refetched.
ALTER TABLE tmdb_entities ADD COLUMN characters TEXT NOT NULL DEFAULT '[]';

-- A reference track translated by a model: one text per reference cue, in
-- order (timing stays the reference's). Cached per item, reference stream,
-- target language and model.
CREATE TABLE ai_subtitle_translations (
    rating_key   TEXT    NOT NULL REFERENCES items (rating_key) ON DELETE CASCADE,
    reference_id INTEGER NOT NULL,
    lang         TEXT    NOT NULL,
    model        TEXT    NOT NULL,
    texts        TEXT    NOT NULL,
    cost         REAL    NOT NULL DEFAULT 0,
    created_at   TEXT    NOT NULL,
    PRIMARY KEY (rating_key, reference_id, lang, model)
);

-- The AI match check of a draft: the cue texts the model said don't mean
-- what the reference says (["…"]), and when it ran ('' = never).
ALTER TABLE subtitle_drafts ADD COLUMN ai_mismatches TEXT NOT NULL DEFAULT '[]';
ALTER TABLE subtitle_drafts ADD COLUMN ai_checked_at TEXT NOT NULL DEFAULT '';
