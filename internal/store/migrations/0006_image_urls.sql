-- Plex artwork URLs per image type (e.g. {"clearLogo": "/library/metadata/1/clearLogo/170"}),
-- so the UI can show the actual Plex logo/background through the image proxy.
-- Filled by the next scan.
ALTER TABLE items ADD COLUMN image_urls TEXT NOT NULL DEFAULT '{}';
