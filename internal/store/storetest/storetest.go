// Package storetest is a contract test suite every store.Store must pass.
package storetest

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/store"
)

func d(m, day int) time.Time { return time.Date(2026, time.Month(m), day, 0, 0, 0, 0, time.UTC) }

func tx(account string, date time.Time, amount core.Money, desc string, n int, bal *core.Money) core.Transaction {
	norm := core.NormalizeDescription(desc)
	return core.Transaction{
		Key: core.DedupeKey(account, date, amount, norm, n), AccountID: account, Date: date, Amount: amount,
		DescriptionRaw: desc, DescriptionNorm: norm, BankType: "Sale", Balance: bal, SourceFile: "a.csv", SourceLine: n + 1,
	}
}

// Run runs the contract against stores produced by newStore.
func Run(t *testing.T, newStore func(t *testing.T) store.Store) {
	ctx := context.Background()
	bal := core.Money(12345)
	a := tx("acct-a", d(5, 14), -500, "CITY PARKING", 1, nil)
	a2 := tx("acct-a", d(5, 14), -500, "CITY PARKING", 2, nil) // identical twin
	b := tx("acct-b", d(6, 1), 166000, "Zelle payment from X", 1, &bal)
	c := tx("acct-a", d(7, 2), -1, "Other", 1, nil)
	batch := store.ImportBatch{AccountID: "acct-a", File: "a.csv", FileSHA256: "abc", ImportedAt: time.Unix(0, 0)}

	t.Run("import then reimport", func(t *testing.T) {
		s := newStore(t)
		st, err := s.Import(ctx, batch, []core.Transaction{a, a2, b})
		if err != nil {
			t.Fatal(err)
		}
		if st != (store.ImportStats{Read: 3, New: 3}) {
			t.Errorf("first import stats = %+v", st)
		}
		st, err = s.Import(ctx, batch, []core.Transaction{a2, b, c})
		if err != nil {
			t.Fatal(err)
		}
		if st != (store.ImportStats{Read: 3, New: 1, Present: 2}) {
			t.Errorf("overlapping import stats = %+v", st)
		}
		all, err := s.Transactions(ctx, store.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 4 {
			t.Fatalf("stored %d, want 4", len(all))
		}
	})

	t.Run("round trip fields", func(t *testing.T) {
		s := newStore(t)
		if _, err := s.Import(ctx, batch, []core.Transaction{b}); err != nil {
			t.Fatal(err)
		}
		got, err := s.Transactions(ctx, store.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || !reflect.DeepEqual(got[0], b) {
			t.Errorf("round trip:\n got  %+v\n want %+v", got, b)
		}
	})

	t.Run("reimport fills a missing card member only", func(t *testing.T) {
		s := newStore(t)
		withM := a
		withM.CardMember = "demo"
		if _, err := s.Import(ctx, batch, []core.Transaction{a, b}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Import(ctx, batch, []core.Transaction{withM}); err != nil {
			t.Fatal(err)
		}
		changed := withM
		changed.CardMember = "other"
		st, err := s.Import(ctx, batch, []core.Transaction{changed})
		if err != nil {
			t.Fatal(err)
		}
		if st != (store.ImportStats{Read: 1, Present: 1}) {
			t.Errorf("stats = %+v", st)
		}
		got, err := s.Transactions(ctx, store.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range got {
			want := map[string]string{a.Key: "demo", b.Key: ""}[g.Key]
			if g.CardMember != want {
				t.Errorf("%s card member = %q, want %q", g.Key, g.CardMember, want)
			}
		}
	})

	t.Run("first import keeps provenance", func(t *testing.T) {
		s := newStore(t)
		if _, err := s.Import(ctx, batch, []core.Transaction{a}); err != nil {
			t.Fatal(err)
		}
		later := a
		later.SourceFile, later.SourceLine = "later.csv", 99
		if _, err := s.Import(ctx, batch, []core.Transaction{later}); err != nil {
			t.Fatal(err)
		}
		got, _ := s.Transactions(ctx, store.Filter{})
		if got[0].SourceFile != "a.csv" {
			t.Errorf("source file = %q, want first import's a.csv", got[0].SourceFile)
		}
	})

	t.Run("categorizations round trip and survive re-import", func(t *testing.T) {
		s := newStore(t)
		if _, err := s.Import(ctx, batch, []core.Transaction{a, b}); err != nil {
			t.Fatal(err)
		}
		ca := a
		ca.Property, ca.Category, ca.Period = "WW", core.Admin, "2026-05"
		ca.PropertySource, ca.CategorySource, ca.Detail, ca.Note = "rule:prop:x", "rule:x", "close to -5", "a note"
		ca.ReviewReasons = []string{core.ReasonPropertyAmbiguous, core.ReasonRuleConflict}
		if err := s.SaveCategorizations(ctx, []core.Transaction{ca}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Import(ctx, batch, []core.Transaction{a}); err != nil { // re-import must not reset
			t.Fatal(err)
		}
		got, _ := s.Transactions(ctx, store.Filter{AccountID: "acct-a"})
		if len(got) != 1 || !reflect.DeepEqual(got[0], ca) {
			t.Errorf("categorization round trip:\n got  %+v\n want %+v", got, ca)
		}
		if err := s.SaveCategorizations(ctx, []core.Transaction{{Key: "missing"}}); err == nil {
			t.Error("saving an unknown key should fail")
		}
	})

	t.Run("decisions", func(t *testing.T) {
		s := newStore(t)
		if _, err := s.Import(ctx, batch, []core.Transaction{a}); err != nil {
			t.Fatal(err)
		}
		d := core.Decision{Key: a.Key, Property: "WW", Category: core.RepairMaintenance, Period: "2025-12", Note: "n", DecidedAt: time.Unix(100, 0).UTC()}
		if err := s.SaveDecision(ctx, d); err != nil {
			t.Fatal(err)
		}
		d.Note = "changed"
		if err := s.SaveDecision(ctx, d); err != nil { // replace
			t.Fatal(err)
		}
		got, err := s.Decisions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || !reflect.DeepEqual(got[a.Key], d) {
			t.Errorf("decisions = %+v, want %+v", got, d)
		}
		if err := s.SaveDecision(ctx, core.Decision{Key: "missing", DecidedAt: time.Unix(0, 0)}); err == nil {
			t.Error("decision for unknown key should fail")
		}
	})

	t.Run("suggestions", func(t *testing.T) {
		s := newStore(t)
		if _, err := s.Import(ctx, batch, []core.Transaction{a}); err != nil {
			t.Fatal(err)
		}
		sg := core.Suggestion{Key: a.Key, Category: core.Admin, Confidence: 0.93, Reason: "r", Model: "m", CreatedAt: time.Unix(200, 0).UTC()}
		if err := s.SaveSuggestion(ctx, sg); err != nil {
			t.Fatal(err)
		}
		sg.Confidence = 0.5
		if err := s.SaveSuggestion(ctx, sg); err != nil {
			t.Fatal(err)
		}
		got, err := s.Suggestions(ctx)
		if err != nil || len(got) != 1 || !reflect.DeepEqual(got[a.Key], sg) {
			t.Errorf("suggestions = %+v, %v; want %+v", got, err, sg)
		}
		if err := s.SaveSuggestion(ctx, core.Suggestion{Key: "missing", CreatedAt: time.Unix(0, 0)}); err == nil {
			t.Error("suggestion for unknown key should fail")
		}
	})

	t.Run("flags", func(t *testing.T) {
		s := newStore(t)
		if _, err := s.Import(ctx, batch, []core.Transaction{a}); err != nil {
			t.Fatal(err)
		}
		f := core.Flag{Key: a.Key, Question: "WW or FK?", CreatedAt: time.Unix(300, 0).UTC()}
		if err := s.SetFlag(ctx, f); err != nil {
			t.Fatal(err)
		}
		got, err := s.Flags(ctx)
		if err != nil || !reflect.DeepEqual(got[a.Key], f) {
			t.Errorf("flags = %+v, %v", got, err)
		}
		if err := s.ClearFlag(ctx, a.Key); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.Flags(ctx); len(got) != 0 {
			t.Errorf("flag not cleared: %+v", got)
		}
		if err := s.ClearFlag(ctx, "missing"); err != nil {
			t.Errorf("clearing a missing flag should be fine: %v", err)
		}
		if err := s.SetFlag(ctx, core.Flag{Key: "missing", CreatedAt: time.Unix(0, 0)}); err == nil {
			t.Error("flag for unknown key should fail")
		}
	})

	t.Run("delete before", func(t *testing.T) {
		s := newStore(t)
		old := tx("acct-a", time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC), -1, "OLD", 1, nil)
		edge := tx("acct-a", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), -1, "EDGE", 1, nil)
		if _, err := s.Import(ctx, batch, []core.Transaction{old, edge}); err != nil {
			t.Fatal(err)
		}
		_ = s.SaveDecision(ctx, core.Decision{Key: old.Key, Category: core.Admin, DecidedAt: time.Unix(0, 0)})
		_ = s.SaveSuggestion(ctx, core.Suggestion{Key: old.Key, Category: core.Admin, CreatedAt: time.Unix(0, 0)})
		_ = s.SetFlag(ctx, core.Flag{Key: old.Key, CreatedAt: time.Unix(0, 0)})
		n, err := s.DeleteBefore(ctx, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		if err != nil || n != 1 {
			t.Fatalf("deleted %d, %v; want 1", n, err)
		}
		left, _ := s.Transactions(ctx, store.Filter{})
		if len(left) != 1 || left[0].Key != edge.Key {
			t.Errorf("left = %+v (the start date itself must stay)", left)
		}
		d, _ := s.Decisions(ctx)
		sg, _ := s.Suggestions(ctx)
		fl, _ := s.Flags(ctx)
		if len(d)+len(sg)+len(fl) != 0 {
			t.Errorf("attached rows not removed: %d %d %d", len(d), len(sg), len(fl))
		}
	})

	t.Run("closed quarters", func(t *testing.T) {
		s := newStore(t)
		q := core.Quarter{Year: 2025, Q: 4}
		first := time.Unix(1000, 0).UTC()
		if err := s.CloseQuarter(ctx, q, first); err != nil {
			t.Fatal(err)
		}
		if err := s.CloseQuarter(ctx, q, time.Unix(2000, 0).UTC()); err != nil { // idempotent
			t.Fatal(err)
		}
		got, err := s.ClosedQuarters(ctx)
		if err != nil || len(got) != 1 || !got["2025Q4"].Equal(first) {
			t.Errorf("closed = %v, %v", got, err)
		}
	})

	t.Run("explanations", func(t *testing.T) {
		s := newStore(t)
		if _, err := s.Import(ctx, batch, []core.Transaction{a, b}); err != nil {
			t.Fatal(err)
		}
		if err := s.SetExplanation(ctx, core.Explanation{Key: "nope", Note: "x", At: time.Unix(1, 0).UTC()}); err == nil {
			t.Error("unknown transaction should fail")
		}
		_ = s.SetExplanation(ctx, core.Explanation{Key: a.Key, Note: "first", At: time.Unix(1, 0).UTC()})
		_ = s.SetExplanation(ctx, core.Explanation{Key: a.Key, Note: "outside account", At: time.Unix(2, 0).UTC()})
		got, err := s.Explanations(ctx)
		if err != nil || len(got) != 1 || got[a.Key].Note != "outside account" || !got[a.Key].At.Equal(time.Unix(2, 0).UTC()) {
			t.Errorf("explanations = %v, %v", got, err)
		}
		if err := s.ClearExplanation(ctx, a.Key); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.Explanations(ctx); len(got) != 0 {
			t.Errorf("after clear: %v", got)
		}
		_ = s.SetExplanation(ctx, core.Explanation{Key: a.Key, Note: "x", At: time.Unix(3, 0).UTC()})
		if _, err := s.DeleteBefore(ctx, a.Date.AddDate(0, 0, 1)); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.Explanations(ctx); len(got) != 0 {
			t.Errorf("trim should remove explanations of removed rows: %v", got)
		}
	})

	t.Run("reopen quarter", func(t *testing.T) {
		s := newStore(t)
		q := core.Quarter{Year: 2026, Q: 1}
		if err := s.ReopenQuarter(ctx, q, time.Unix(500, 0).UTC()); err == nil {
			t.Error("reopening an open quarter should fail")
		}
		_ = s.CloseQuarter(ctx, q, time.Unix(1000, 0).UTC())
		if err := s.ReopenQuarter(ctx, q, time.Unix(2000, 0).UTC()); err != nil {
			t.Fatal(err)
		}
		closed, _ := s.ClosedQuarters(ctx)
		re, err := s.Reopened(ctx)
		if _, still := closed["2026Q1"]; still || err != nil || !re["2026Q1"].Equal(time.Unix(2000, 0).UTC()) {
			t.Errorf("closed %v, reopened %v, %v", closed, re, err)
		}
		_ = s.CloseQuarter(ctx, q, time.Unix(3000, 0).UTC()) // closing again takes the new time
		if closed, _ = s.ClosedQuarters(ctx); !closed["2026Q1"].Equal(time.Unix(3000, 0).UTC()) {
			t.Errorf("re-close: %v", closed)
		}
	})

	t.Run("filter and order", func(t *testing.T) {
		s := newStore(t)
		if _, err := s.Import(ctx, batch, []core.Transaction{c, b, a2, a}); err != nil {
			t.Fatal(err)
		}
		got, _ := s.Transactions(ctx, store.Filter{AccountID: "acct-a", From: d(5, 1), To: d(6, 30)})
		if len(got) != 2 || got[0].AccountID != "acct-a" || !got[0].Date.Equal(d(5, 14)) {
			t.Errorf("filtered = %+v", got)
		}
		all, _ := s.Transactions(ctx, store.Filter{})
		for i := 1; i < len(all); i++ {
			if all[i].Date.Before(all[i-1].Date) {
				t.Error("not ordered by date")
			}
		}
	})
}
