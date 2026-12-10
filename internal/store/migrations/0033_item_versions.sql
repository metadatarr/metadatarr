-- An item's versions when Plex holds more than one file of it (#117): a JSON
-- list of {"resolution", "external", "embedded"} (subtitle languages per file,
-- an external language once per track), '[]' for an item with one version.
ALTER TABLE items ADD COLUMN versions TEXT NOT NULL DEFAULT '[]';
