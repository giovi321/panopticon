-- Dashboard pages (decision 71). Pages are ordered by position, lowest
-- first; the first page opens at #/status. An empty layout means the page
-- shows its default: the built-in default for home, no cards for any other
-- page. Reset sets it back to empty; the row stays. home always has a row.
ALTER TABLE dashboards ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
INSERT INTO dashboards (id, name, layout, created_at, updated_at, position)
SELECT 'home', 'Home', '', strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), 0
WHERE NOT EXISTS (SELECT 1 FROM dashboards WHERE id = 'home');
