// Package store defines the storage interface the core packages use.
// Implementations live in subpackages (sqlite now, Postgres in Phase 4);
// core packages depend only on this interface (SPEC.md §11).
package store

import (
	"context"
	"sort"
	"time"

	"github.com/ipramono/rentbook/internal/core"
)

// ImportBatch records one file import.
type ImportBatch struct {
	AccountID  string
	File       string // base name
	FileSHA256 string
	ImportedAt time.Time
}

// ImportStats reports what an import added.
type ImportStats struct {
	Read    int // rows parsed from the file
	New     int // transactions not seen before
	Present int // already stored (overlapping re-export)
}

// Filter selects transactions. Zero values mean "any".
type Filter struct {
	AccountID string
	From, To  time.Time // inclusive dates
}

// Store is the persistence boundary for rentbook.
type Store interface {
	// Import stores a batch atomically. Transactions whose Key already exists
	// are counted as Present and left unchanged (first import wins provenance),
	// except that an empty CardMember is filled in from the new row.
	Import(ctx context.Context, b ImportBatch, txns []core.Transaction) (ImportStats, error)
	// Transactions returns matching transactions ordered by date, account, key.
	Transactions(ctx context.Context, f Filter) ([]core.Transaction, error)
	// SaveCategorizations stores the categorization fields (Property through
	// Note) of the given transactions, matched by Key. Import fields are untouched.
	SaveCategorizations(ctx context.Context, txns []core.Transaction) error
	// SaveDecision stores or replaces the owner's decision for one key.
	SaveDecision(ctx context.Context, d core.Decision) error
	// Decisions returns every saved decision, by key.
	Decisions(ctx context.Context) (map[string]core.Decision, error)
	// SaveSuggestion stores or replaces the AI suggestion for one key.
	SaveSuggestion(ctx context.Context, s core.Suggestion) error
	// Suggestions returns every saved AI suggestion, by key.
	Suggestions(ctx context.Context) (map[string]core.Suggestion, error)
	// SetExplanation marks a reconcile item (a transaction) as explained.
	SetExplanation(ctx context.Context, e core.Explanation) error
	// ClearExplanation removes it (no error if there is none).
	ClearExplanation(ctx context.Context, key string) error
	// Explanations returns every explanation, by key.
	Explanations(ctx context.Context) (map[string]core.Explanation, error)
	// SetFlag stores or replaces a "discuss on call" flag.
	SetFlag(ctx context.Context, f core.Flag) error
	// ClearFlag removes a flag (no error if there is none).
	ClearFlag(ctx context.Context, key string) error
	// Flags returns every flag, by key.
	Flags(ctx context.Context) (map[string]core.Flag, error)
	// DeleteBefore removes transactions dated before t, with their decisions,
	// AI suggestions and flags. It returns how many transactions were removed.
	DeleteBefore(ctx context.Context, t time.Time) (int, error)
	// CloseQuarter marks a quarter closed (idempotent; keeps the first close time).
	CloseQuarter(ctx context.Context, q core.Quarter, at time.Time) error
	// ClosedQuarters returns closed quarters ("2026Q3") and when they were closed.
	ClosedQuarters(ctx context.Context) (map[string]time.Time, error)
	// ReopenQuarter removes a quarter's closed mark and records when it was
	// reopened. Reopening a quarter that isn't closed is an error.
	ReopenQuarter(ctx context.Context, q core.Quarter, at time.Time) error
	// Reopened returns, per quarter, when it was last reopened.
	Reopened(ctx context.Context) (map[string]time.Time, error)
	Close() error
}

// SortTransactions orders transactions by date, account, then key, the order
// every Store implementation returns.
func SortTransactions(ts []core.Transaction) {
	sort.Slice(ts, func(i, j int) bool {
		a, b := ts[i], ts[j]
		if !a.Date.Equal(b.Date) {
			return a.Date.Before(b.Date)
		}
		if a.AccountID != b.AccountID {
			return a.AccountID < b.AccountID
		}
		return a.Key < b.Key
	})
}
