package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ipramono/rentbook/internal/store"
	"github.com/ipramono/rentbook/internal/store/storetest"
)

func TestContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Store {
		s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

func TestReopenKeepsDataAndSkipsMigrations(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(ctx, store.ImportBatch{AccountID: "a", File: "f"}, nil); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = Open(ctx, path) // migrations must not re-run
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var batches int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM import_batches`).Scan(&batches); err != nil || batches != 1 {
		t.Errorf("batches = %d, %v", batches, err)
	}
}
