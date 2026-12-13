-- The ✦ AI check job (#157, storyboard 10f): the final score of the subtitle
-- Plex has for an item (its sync as it is and the AI's confidence that its
-- lines say what the reference says). Nothing is written to Plex. A result
-- counts while the item's checked track (subtitle_sync.stream_id) is the same.
CREATE TABLE subtitle_ai_checks (
	rating_key TEXT NOT NULL,
	lang TEXT NOT NULL,
	stream_id INTEGER NOT NULL,
	sync INTEGER NOT NULL,
	verdict TEXT NOT NULL,
	confidence REAL NOT NULL,
	reason TEXT NOT NULL DEFAULT '',
	score INTEGER NOT NULL,
	lines INTEGER NOT NULL DEFAULT 0,
	bad INTEGER NOT NULL DEFAULT 0,
	cost REAL NOT NULL DEFAULT 0,
	model TEXT NOT NULL DEFAULT '',
	checked_at TEXT NOT NULL,
	PRIMARY KEY (rating_key, lang)
);
