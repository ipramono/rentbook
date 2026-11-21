CREATE TABLE import_batches (
    id           INTEGER PRIMARY KEY,
    account_id   TEXT    NOT NULL,
    file         TEXT    NOT NULL,
    file_sha256  TEXT    NOT NULL,
    imported_at  TEXT    NOT NULL,   -- RFC 3339 UTC
    rows_read    INTEGER NOT NULL,
    rows_new     INTEGER NOT NULL
);

CREATE TABLE transactions (
    key              TEXT    PRIMARY KEY,
    account_id       TEXT    NOT NULL,
    date             TEXT    NOT NULL,   -- YYYY-MM-DD
    amount_cents     INTEGER NOT NULL,   -- money out negative
    description_raw  TEXT    NOT NULL,
    description_norm TEXT    NOT NULL,
    bank_type        TEXT    NOT NULL DEFAULT '',
    check_no         TEXT    NOT NULL DEFAULT '',
    balance_cents    INTEGER,            -- NULL when the export has no balance
    source_file      TEXT    NOT NULL,
    source_line      INTEGER NOT NULL,
    batch_id         INTEGER NOT NULL REFERENCES import_batches(id)
);

CREATE INDEX transactions_account_date ON transactions(account_id, date);
CREATE INDEX transactions_date ON transactions(date);
