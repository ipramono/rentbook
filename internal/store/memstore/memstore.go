// Package memstore is an in-memory store.Store for tests.
package memstore

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/store"
)

// Store is a goroutine-safe in-memory store.
type Store struct {
	mu          sync.Mutex
	txns        map[string]core.Transaction
	batches     []store.ImportBatch
	decisions   map[string]core.Decision
	suggestions map[string]core.Suggestion
	closed      map[string]time.Time
	reopened    map[string]time.Time
	explained   map[string]core.Explanation
	flags       map[string]core.Flag
}

// New returns an empty store.
func New() *Store {
	return &Store{txns: map[string]core.Transaction{}, decisions: map[string]core.Decision{}, suggestions: map[string]core.Suggestion{}, closed: map[string]time.Time{}, reopened: map[string]time.Time{}, explained: map[string]core.Explanation{}, flags: map[string]core.Flag{}}
}

// Import implements store.Store.
func (s *Store) Import(_ context.Context, b store.ImportBatch, txns []core.Transaction) (store.ImportStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := store.ImportStats{Read: len(txns)}
	for _, t := range txns {
		if old, ok := s.txns[t.Key]; ok {
			st.Present++
			if old.CardMember == "" && t.CardMember != "" {
				old.CardMember = t.CardMember
				s.txns[t.Key] = old
			}
			continue
		}
		if t.Balance != nil {
			b := *t.Balance
			t.Balance = &b
		}
		s.txns[t.Key] = t
		st.New++
	}
	s.batches = append(s.batches, b)
	return st, nil
}

// Transactions implements store.Store.
func (s *Store) Transactions(_ context.Context, f store.Filter) ([]core.Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.Transaction
	for _, t := range s.txns {
		if f.AccountID != "" && t.AccountID != f.AccountID {
			continue
		}
		if !f.From.IsZero() && t.Date.Before(f.From) {
			continue
		}
		if !f.To.IsZero() && t.Date.After(f.To) {
			continue
		}
		t.ReviewReasons = append([]string(nil), t.ReviewReasons...)
		out = append(out, t)
	}
	store.SortTransactions(out)
	return out, nil
}

// SaveCategorizations implements store.Store.
func (s *Store) SaveCategorizations(_ context.Context, txns []core.Transaction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range txns {
		t, ok := s.txns[c.Key]
		if !ok {
			return fmt.Errorf("memstore: unknown transaction %s", c.Key)
		}
		t.Property, t.Category, t.Period = c.Property, c.Category, c.Period
		t.PropertySource, t.CategorySource, t.Detail, t.Note = c.PropertySource, c.CategorySource, c.Detail, c.Note
		t.ReviewReasons = append([]string(nil), c.ReviewReasons...)
		s.txns[c.Key] = t
	}
	return nil
}

// SaveDecision implements store.Store.
func (s *Store) SaveDecision(_ context.Context, d core.Decision) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.txns[d.Key]; !ok {
		return fmt.Errorf("memstore: unknown transaction %s", d.Key)
	}
	s.decisions[d.Key] = d
	return nil
}

// Decisions implements store.Store.
func (s *Store) Decisions(_ context.Context) (map[string]core.Decision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]core.Decision, len(s.decisions))
	for k, v := range s.decisions {
		out[k] = v
	}
	return out, nil
}

// SaveSuggestion implements store.Store.
func (s *Store) SaveSuggestion(_ context.Context, sg core.Suggestion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.txns[sg.Key]; !ok {
		return fmt.Errorf("memstore: unknown transaction %s", sg.Key)
	}
	s.suggestions[sg.Key] = sg
	return nil
}

// Suggestions implements store.Store.
func (s *Store) Suggestions(_ context.Context) (map[string]core.Suggestion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]core.Suggestion, len(s.suggestions))
	for k, v := range s.suggestions {
		out[k] = v
	}
	return out, nil
}

// SetFlag implements store.Store.
func (s *Store) SetFlag(_ context.Context, f core.Flag) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.txns[f.Key]; !ok {
		return fmt.Errorf("memstore: unknown transaction %s", f.Key)
	}
	s.flags[f.Key] = f
	return nil
}

// SetExplanation implements store.Store.
func (s *Store) SetExplanation(_ context.Context, e core.Explanation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.txns[e.Key]; !ok {
		return fmt.Errorf("memstore: unknown transaction %s", e.Key)
	}
	s.explained[e.Key] = e
	return nil
}

// ClearExplanation implements store.Store.
func (s *Store) ClearExplanation(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.explained, key)
	return nil
}

// Explanations implements store.Store.
func (s *Store) Explanations(_ context.Context) (map[string]core.Explanation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]core.Explanation, len(s.explained))
	for k, v := range s.explained {
		out[k] = v
	}
	return out, nil
}

// ClearFlag implements store.Store.
func (s *Store) ClearFlag(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.flags, key)
	return nil
}

// Flags implements store.Store.
func (s *Store) Flags(_ context.Context) (map[string]core.Flag, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]core.Flag, len(s.flags))
	for k, v := range s.flags {
		out[k] = v
	}
	return out, nil
}

// DeleteBefore implements store.Store.
func (s *Store) DeleteBefore(_ context.Context, t time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k, x := range s.txns {
		if x.Date.Before(t) {
			delete(s.txns, k)
			delete(s.decisions, k)
			delete(s.suggestions, k)
			delete(s.flags, k)
			delete(s.explained, k)
			n++
		}
	}
	return n, nil
}

// CloseQuarter implements store.Store.
func (s *Store) CloseQuarter(_ context.Context, q core.Quarter, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.closed[q.String()]; !ok {
		s.closed[q.String()] = at
	}
	return nil
}

// ClosedQuarters implements store.Store.
func (s *Store) ClosedQuarters(_ context.Context) (map[string]time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]time.Time, len(s.closed))
	for k, v := range s.closed {
		out[k] = v
	}
	return out, nil
}

// Close implements store.Store.
func (s *Store) Close() error { return nil }

var _ store.Store = (*Store)(nil)

// ReopenQuarter implements store.Store.
func (s *Store) ReopenQuarter(_ context.Context, q core.Quarter, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.closed[q.String()]; !ok {
		return fmt.Errorf("%s is not closed", q)
	}
	delete(s.closed, q.String())
	s.reopened[q.String()] = at
	return nil
}

// Reopened implements store.Store.
func (s *Store) Reopened(_ context.Context) (map[string]time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]time.Time, len(s.reopened))
	for k, v := range s.reopened {
		out[k] = v
	}
	return out, nil
}
