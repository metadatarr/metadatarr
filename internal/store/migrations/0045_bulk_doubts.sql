-- What the review of a batch action shows of each change (#271): the language
-- of an image (ISO 639-1, 'none' = no text, '' = unknown), and why the row
-- starts unticked ('' = it does not): language | small | title | year.
ALTER TABLE bulk_items ADD COLUMN lang TEXT NOT NULL DEFAULT '';
ALTER TABLE bulk_items ADD COLUMN doubt TEXT NOT NULL DEFAULT '';
