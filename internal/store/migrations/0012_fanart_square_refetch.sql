-- fanart.tv entities cached before square art was parsed: mark them stale so
-- the next scan fetches them again.
UPDATE fanart_entities SET fetched_at = '';
