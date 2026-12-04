-- Reopening a closed quarter is recorded (owner decision 2026-11-23).
CREATE TABLE quarter_reopens (
    quarter     TEXT NOT NULL,   -- e.g. 2026Q3
    reopened_at TEXT NOT NULL    -- RFC 3339 UTC
);
