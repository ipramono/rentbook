-- "Discuss on call" flags (SPEC.md §17.4 item 6).
CREATE TABLE flags (
    key        TEXT PRIMARY KEY REFERENCES transactions(key),
    question   TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL              -- RFC 3339 UTC
);
