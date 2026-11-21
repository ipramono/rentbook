ALTER TABLE transactions ADD COLUMN property        TEXT NOT NULL DEFAULT '';
ALTER TABLE transactions ADD COLUMN category        TEXT NOT NULL DEFAULT '';
ALTER TABLE transactions ADD COLUMN period          TEXT NOT NULL DEFAULT '';  -- YYYY-MM
ALTER TABLE transactions ADD COLUMN property_source TEXT NOT NULL DEFAULT '';
ALTER TABLE transactions ADD COLUMN category_source TEXT NOT NULL DEFAULT '';
ALTER TABLE transactions ADD COLUMN detail          TEXT NOT NULL DEFAULT '';
ALTER TABLE transactions ADD COLUMN review_reasons  TEXT NOT NULL DEFAULT '';  -- comma-separated
ALTER TABLE transactions ADD COLUMN note            TEXT NOT NULL DEFAULT '';

CREATE TABLE decisions (
    key        TEXT PRIMARY KEY REFERENCES transactions(key),
    property   TEXT NOT NULL DEFAULT '',
    category   TEXT NOT NULL DEFAULT '',
    period     TEXT NOT NULL DEFAULT '',
    note       TEXT NOT NULL DEFAULT '',
    decided_at TEXT NOT NULL              -- RFC 3339 UTC
);
