CREATE TABLE ai_suggestions (
    key        TEXT PRIMARY KEY REFERENCES transactions(key),
    category   TEXT NOT NULL,
    confidence REAL NOT NULL,
    reason     TEXT NOT NULL DEFAULT '',
    model      TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL              -- RFC 3339 UTC
);
