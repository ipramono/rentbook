// Package sqlite implements store.Store on SQLite using a pure-Go driver (no cgo).
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/store"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store is a SQLite-backed store.Store.
type Store struct{ db *sql.DB }

var _ store.Store = (*Store)(nil)

// Open opens (creating if needed) the database at path and applies migrations.
// Use ":memory:" for a throwaway database.
func Open(ctx context.Context, path string) (*Store, error) {
	dsn := path
	if path != ":memory:" {
		dsn = "file:" + path
	}
	dsn += "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer; also keeps :memory: a single database
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite: migrate %s: %w", path, err)
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY)`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		v, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("bad migration name %q", name)
		}
		var done int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, v).Scan(&done); err != nil {
			return err
		}
		if done > 0 {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("%s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES (?)`, v); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Import implements store.Store.
func (s *Store) Import(ctx context.Context, b store.ImportBatch, txns []core.Transaction) (st store.ImportStats, err error) {
	st.Read = len(txns)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return st, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO import_batches (account_id, file, file_sha256, imported_at, rows_read, rows_new) VALUES (?, ?, ?, ?, ?, 0)`,
		b.AccountID, b.File, b.FileSHA256, b.ImportedAt.UTC().Format(time.RFC3339), len(txns))
	if err != nil {
		return st, err
	}
	batchID, err := res.LastInsertId()
	if err != nil {
		return st, err
	}
	ins, err := tx.PrepareContext(ctx, `INSERT INTO transactions
		(key, account_id, date, amount_cents, description_raw, description_norm, bank_type, check_no, card_member, balance_cents, source_file, source_line, batch_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(key) DO NOTHING`)
	if err != nil {
		return st, err
	}
	defer func() { _ = ins.Close() }()
	// A re-import fills in the card member of rows stored before it was read.
	fill, err := tx.PrepareContext(ctx, `UPDATE transactions SET card_member = ? WHERE key = ? AND card_member = ''`)
	if err != nil {
		return st, err
	}
	defer func() { _ = fill.Close() }()
	for _, t := range txns {
		if t.Key == "" {
			return st, errors.New("sqlite: transaction without key")
		}
		var bal any
		if t.Balance != nil {
			bal = int64(*t.Balance)
		}
		r, err := ins.ExecContext(ctx, t.Key, t.AccountID, t.Date.Format(core.DateLayout), int64(t.Amount),
			t.DescriptionRaw, t.DescriptionNorm, t.BankType, t.CheckNo, t.CardMember, bal, t.SourceFile, t.SourceLine, batchID)
		if err != nil {
			return st, err
		}
		if n, _ := r.RowsAffected(); n == 1 {
			st.New++
			continue
		}
		st.Present++
		if t.CardMember != "" {
			if _, err := fill.ExecContext(ctx, t.CardMember, t.Key); err != nil {
				return st, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE import_batches SET rows_new = ? WHERE id = ?`, st.New, batchID); err != nil {
		return st, err
	}
	return st, tx.Commit()
}

// Transactions implements store.Store.
func (s *Store) Transactions(ctx context.Context, f store.Filter) ([]core.Transaction, error) {
	q := `SELECT key, account_id, date, amount_cents, description_raw, description_norm, bank_type, check_no, card_member, balance_cents, source_file, source_line,
		property, category, period, property_source, category_source, detail, review_reasons, note
		FROM transactions WHERE 1=1`
	var args []any
	if f.AccountID != "" {
		q += ` AND account_id = ?`
		args = append(args, f.AccountID)
	}
	if !f.From.IsZero() {
		q += ` AND date >= ?`
		args = append(args, f.From.Format(core.DateLayout))
	}
	if !f.To.IsZero() {
		q += ` AND date <= ?`
		args = append(args, f.To.Format(core.DateLayout))
	}
	q += ` ORDER BY date, account_id, key`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []core.Transaction
	for rows.Next() {
		var t core.Transaction
		var date string
		var amount int64
		var bal sql.NullInt64
		var category, reasons string
		if err := rows.Scan(&t.Key, &t.AccountID, &date, &amount, &t.DescriptionRaw, &t.DescriptionNorm,
			&t.BankType, &t.CheckNo, &t.CardMember, &bal, &t.SourceFile, &t.SourceLine,
			&t.Property, &category, &t.Period, &t.PropertySource, &t.CategorySource, &t.Detail, &reasons, &t.Note); err != nil {
			return nil, err
		}
		t.Category = core.Category(category)
		if reasons != "" {
			t.ReviewReasons = strings.Split(reasons, ",")
		}
		if t.Date, err = time.Parse(core.DateLayout, date); err != nil {
			return nil, fmt.Errorf("sqlite: bad stored date %q: %w", date, err)
		}
		t.Amount = core.Money(amount)
		if bal.Valid {
			b := core.Money(bal.Int64)
			t.Balance = &b
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SaveCategorizations implements store.Store.
func (s *Store) SaveCategorizations(ctx context.Context, txns []core.Transaction) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	up, err := tx.PrepareContext(ctx, `UPDATE transactions SET property = ?, category = ?, period = ?,
		property_source = ?, category_source = ?, detail = ?, review_reasons = ?, note = ? WHERE key = ?`)
	if err != nil {
		return err
	}
	defer func() { _ = up.Close() }()
	for _, t := range txns {
		r, err := up.ExecContext(ctx, t.Property, string(t.Category), t.Period, t.PropertySource, t.CategorySource,
			t.Detail, strings.Join(t.ReviewReasons, ","), t.Note, t.Key)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n != 1 {
			return fmt.Errorf("sqlite: unknown transaction %s", t.Key)
		}
	}
	return tx.Commit()
}

// SaveDecision implements store.Store.
func (s *Store) SaveDecision(ctx context.Context, d core.Decision) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO decisions (key, property, category, period, note, decided_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET property = excluded.property, category = excluded.category,
			period = excluded.period, note = excluded.note, decided_at = excluded.decided_at`,
		d.Key, d.Property, string(d.Category), d.Period, d.Note, d.DecidedAt.UTC().Format(time.RFC3339))
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return fmt.Errorf("sqlite: unknown transaction %s", d.Key)
	}
	return err
}

// Decisions implements store.Store.
func (s *Store) Decisions(ctx context.Context) (map[string]core.Decision, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, property, category, period, note, decided_at FROM decisions`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]core.Decision{}
	for rows.Next() {
		var d core.Decision
		var cat, at string
		if err := rows.Scan(&d.Key, &d.Property, &cat, &d.Period, &d.Note, &at); err != nil {
			return nil, err
		}
		d.Category = core.Category(cat)
		if d.DecidedAt, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, fmt.Errorf("sqlite: bad decided_at %q", at)
		}
		out[d.Key] = d
	}
	return out, rows.Err()
}

// SaveSuggestion implements store.Store.
func (s *Store) SaveSuggestion(ctx context.Context, sg core.Suggestion) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_suggestions (key, category, confidence, reason, model, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET category = excluded.category, confidence = excluded.confidence,
			reason = excluded.reason, model = excluded.model, created_at = excluded.created_at`,
		sg.Key, string(sg.Category), sg.Confidence, sg.Reason, sg.Model, sg.CreatedAt.UTC().Format(time.RFC3339))
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return fmt.Errorf("sqlite: unknown transaction %s", sg.Key)
	}
	return err
}

// Suggestions implements store.Store.
func (s *Store) Suggestions(ctx context.Context) (map[string]core.Suggestion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, category, confidence, reason, model, created_at FROM ai_suggestions`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]core.Suggestion{}
	for rows.Next() {
		var sg core.Suggestion
		var cat, at string
		if err := rows.Scan(&sg.Key, &cat, &sg.Confidence, &sg.Reason, &sg.Model, &at); err != nil {
			return nil, err
		}
		sg.Category = core.Category(cat)
		if sg.CreatedAt, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, fmt.Errorf("sqlite: bad created_at %q", at)
		}
		out[sg.Key] = sg
	}
	return out, rows.Err()
}

// SetFlag implements store.Store.
func (s *Store) SetFlag(ctx context.Context, f core.Flag) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO flags (key, question, created_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET question = excluded.question, created_at = excluded.created_at`,
		f.Key, f.Question, f.CreatedAt.UTC().Format(time.RFC3339))
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return fmt.Errorf("sqlite: unknown transaction %s", f.Key)
	}
	return err
}

// SetExplanation implements store.Store.
func (s *Store) SetExplanation(ctx context.Context, e core.Explanation) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO explanations (key, note, explained_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET note = excluded.note, explained_at = excluded.explained_at`,
		e.Key, e.Note, e.At.UTC().Format(time.RFC3339))
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return fmt.Errorf("sqlite: unknown transaction %s", e.Key)
	}
	return err
}

// ClearExplanation implements store.Store.
func (s *Store) ClearExplanation(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM explanations WHERE key = ?`, key)
	return err
}

// Explanations implements store.Store.
func (s *Store) Explanations(ctx context.Context) (map[string]core.Explanation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, note, explained_at FROM explanations`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]core.Explanation{}
	for rows.Next() {
		var e core.Explanation
		var at string
		if err := rows.Scan(&e.Key, &e.Note, &at); err != nil {
			return nil, err
		}
		if e.At, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, fmt.Errorf("sqlite: bad explained_at %q", at)
		}
		out[e.Key] = e
	}
	return out, rows.Err()
}

// ClearFlag implements store.Store.
func (s *Store) ClearFlag(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM flags WHERE key = ?`, key)
	return err
}

// Flags implements store.Store.
func (s *Store) Flags(ctx context.Context) (map[string]core.Flag, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, question, created_at FROM flags`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]core.Flag{}
	for rows.Next() {
		var f core.Flag
		var at string
		if err := rows.Scan(&f.Key, &f.Question, &at); err != nil {
			return nil, err
		}
		if f.CreatedAt, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, fmt.Errorf("sqlite: bad created_at %q", at)
		}
		out[f.Key] = f
	}
	return out, rows.Err()
}

// DeleteBefore implements store.Store. It runs in one transaction.
func (s *Store) DeleteBefore(ctx context.Context, t time.Time) (n int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	day := t.Format(core.DateLayout)
	for _, table := range []string{"decisions", "ai_suggestions", "flags", "explanations"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE key IN (SELECT key FROM transactions WHERE date < ?)`, day); err != nil {
			return 0, err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM transactions WHERE date < ?`, day)
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	return int(affected), tx.Commit()
}

// CloseQuarter implements store.Store.
func (s *Store) CloseQuarter(ctx context.Context, q core.Quarter, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO closed_quarters (quarter, closed_at) VALUES (?, ?) ON CONFLICT(quarter) DO NOTHING`,
		q.String(), at.UTC().Format(time.RFC3339))
	return err
}

// ClosedQuarters implements store.Store.
func (s *Store) ClosedQuarters(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT quarter, closed_at FROM closed_quarters`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]time.Time{}
	for rows.Next() {
		var q, at string
		if err := rows.Scan(&q, &at); err != nil {
			return nil, err
		}
		t, err := time.Parse(time.RFC3339, at)
		if err != nil {
			return nil, fmt.Errorf("sqlite: bad closed_at %q", at)
		}
		out[q] = t
	}
	return out, rows.Err()
}

// ReopenQuarter implements store.Store.
func (s *Store) ReopenQuarter(ctx context.Context, q core.Quarter, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM closed_quarters WHERE quarter = ?`, q.String())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%s is not closed", q)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO quarter_reopens (quarter, reopened_at) VALUES (?, ?)`, q.String(), at.UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return tx.Commit()
}

// Reopened implements store.Store.
func (s *Store) Reopened(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT quarter, MAX(reopened_at) FROM quarter_reopens GROUP BY quarter`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]time.Time{}
	for rows.Next() {
		var q, at string
		if err := rows.Scan(&q, &at); err != nil {
			return nil, err
		}
		t, err := time.Parse(time.RFC3339, at)
		if err != nil {
			return nil, fmt.Errorf("sqlite: bad reopened_at %q", at)
		}
		out[q] = t
	}
	return out, rows.Err()
}

// Close implements store.Store.
func (s *Store) Close() error { return s.db.Close() }
