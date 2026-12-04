-- Reconcile items the owner marked as explained (owner decision 2026-11-23):
-- correct, but the other side is outside the imported accounts.
CREATE TABLE explanations (
    key          TEXT PRIMARY KEY REFERENCES transactions(key),
    note         TEXT NOT NULL,
    explained_at TEXT NOT NULL              -- RFC 3339 UTC
);
