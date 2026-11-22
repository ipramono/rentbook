CREATE TABLE closed_quarters (
    quarter   TEXT PRIMARY KEY,   -- e.g. 2026Q3
    closed_at TEXT NOT NULL       -- RFC 3339 UTC
);
