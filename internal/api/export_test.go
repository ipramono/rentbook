package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/store"
)

func exportOf(t *testing.T, s *Server, q string) exportJSON {
	t.Helper()
	w := do(t, s, req{path: "/api/export?quarter=" + q, token: s.Token()})
	if w.Code != 200 {
		t.Fatalf("export: %d %s", w.Code, w.Body.String())
	}
	var e exportJSON
	_ = json.Unmarshal(w.Body.Bytes(), &e)
	return e
}

// TestExportCloseReopen: copyable rows per property, close refused while rows
// need review, a closed quarter is read-only (decisions refused, rules and
// matching don't change it), and reopening is recorded and unlocks it.
func TestExportCloseReopen(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	e := exportOf(t, s, "2026Q1")
	if e.NeedsReview == 0 || len(e.Properties) != 3 {
		t.Fatalf("expected open rows and 3 properties: %+v", e)
	}
	for _, p := range e.Properties {
		lines := strings.Split(strings.TrimSuffix(p.TSV, "\n"), "\n")
		if p.Rows == 0 || len(lines) != p.Rows {
			t.Errorf("%s: %d rows but %d TSV lines", p.Code, p.Rows, len(lines))
		}
		for _, l := range lines {
			if n := strings.Count(l, "\t"); n != 6 {
				t.Fatalf("%s: want 7 columns (B..H), got %d in %q", p.Code, n+1, l)
			}
			if strings.HasPrefix(l, "Date") {
				t.Errorf("TSV must not have a header")
			}
		}
		if len(p.Totals) == 0 {
			t.Errorf("%s: totals missing", p.Code)
		}
	}
	if w := post(t, s, "POST", "/api/quarters/2026Q1/close", nil); w.Code != 409 {
		t.Fatalf("close with open rows: %d", w.Code)
	}
	for _, c := range review(t, s, "quarter=2026Q1").Cards {
		p := c.Property
		if p == "" {
			p = "SP"
		}
		if w := post(t, s, "POST", "/api/decisions", decisionReq{Key: c.Key, Category: "Admin", Property: p}); w.Code != 200 {
			t.Fatalf("decide: %d %s", w.Code, w.Body.String())
		}
	}
	if w := post(t, s, "POST", "/api/quarters/2026Q1/close", nil); w.Code != 200 {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	if w := post(t, s, "POST", "/api/quarters/2026Q1/close", nil); w.Code != 409 {
		t.Errorf("closing twice: %d", w.Code)
	}
	rv := review(t, s, "quarter=2026Q1&filter=all")
	if rv.ClosedAt == "" {
		t.Error("review should say the quarter is closed")
	}
	row := rv.Cards[0]
	for _, c := range rv.Cards {
		if c.Category != "Utility" && c.Property != "WW" {
			row = c
			break
		}
	}
	if row.Category == "Utility" || row.Property == "WW" {
		t.Fatal("need a row that isn't already Utility/WW")
	}
	if w := post(t, s, "POST", "/api/decisions", decisionReq{Key: row.Key, Category: "Utility", Property: "WW"}); w.Code != 409 {
		t.Errorf("decision on a closed quarter: %d", w.Code)
	}
	// A Q2 row can't be moved into closed Q1 unless it is a late item.
	q2 := review(t, s, "quarter=2026Q2&filter=all").Cards[0]
	if w := post(t, s, "POST", "/api/decisions", decisionReq{Key: q2.Key, Category: "Admin", Property: "SP", Period: "2026-02"}); w.Code != 200 {
		t.Errorf("late item (posted after the closed quarter) should be allowed: %d %s", w.Code, w.Body.String())
	}
	if late := exportOf(t, s, "2026Q2").LateItems; len(late) != 1 || late[0].BelongsTo != "2026Q1" {
		t.Errorf("late items: %+v", late)
	}
	// Frozen: a decision written behind the API's back doesn't change a closed row.
	_ = s.opt.Store.SaveDecision(ctx, core.Decision{Key: row.Key, Category: core.Utility, Property: "WW", DecidedAt: time.Now()})
	if _, err := categorize.Run(ctx, s.opt.Config, s.engine(), s.opt.Store); err != nil {
		t.Fatal(err)
	}
	if got := find(t, s, row.Key); string(got.Category) != row.Category || got.Property != row.Property {
		t.Errorf("closed row changed: %s %s -> %s %s", row.Category, row.Property, got.Category, got.Property)
	}
	// Reopen: recorded, unlocks, and the pending change applies.
	if w := post(t, s, "POST", "/api/quarters/2026Q1/reopen", nil); w.Code != 200 {
		t.Fatalf("reopen: %d %s", w.Code, w.Body.String())
	}
	if e := exportOf(t, s, "2026Q1"); e.ClosedAt != "" || e.ReopenedAt == "" {
		t.Errorf("reopen not recorded: %+v", e)
	}
	if got := find(t, s, row.Key); got.Category != core.Utility {
		t.Errorf("after reopen the row should follow its decision: %s", got.Category)
	}
	if w := post(t, s, "POST", "/api/quarters/2026Q1/reopen", nil); w.Code != 409 {
		t.Errorf("reopening an open quarter: %d", w.Code)
	}
}

func find(t *testing.T, s *Server, key string) core.Transaction {
	t.Helper()
	all, err := s.opt.Store.Transactions(context.Background(), store.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range all {
		if x.Key == key {
			return x
		}
	}
	t.Fatalf("no row %s", key)
	return core.Transaction{}
}
