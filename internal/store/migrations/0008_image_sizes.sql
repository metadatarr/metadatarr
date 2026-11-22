-- Size of each Plex artwork, measured by the scanner from the image header:
-- {"poster": {"path": "/library/metadata/1/thumb/170", "width": 1000, "height": 1500}, ...}.
-- An image is measured again only when its path changes. Filled by the next scan.
ALTER TABLE items ADD COLUMN image_sizes TEXT NOT NULL DEFAULT '{}';

-- Minimum image size of the resolution checks (NULL: the check's default).
ALTER TABLE check_config ADD COLUMN min_width INTEGER;
ALTER TABLE check_config ADD COLUMN min_height INTEGER;
