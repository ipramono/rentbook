package categorize

import (
	"bytes"
	"context"
	"encoding/csv"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/fixtures"
	"github.com/ipramono/rentbook/internal/importer"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store"
	"github.com/ipramono/rentbook/internal/store/memstore"
)

const fixturesDir = "../../testdata/fixtures"

type world struct {
	cfg   *config.Config
	st    *memstore.Store
	keyAt map[string]string // "exports/file.csv:line" -> key
	byKey map[string]core.Transaction
}

// load imports every fixture, replays decisions.yaml, and categorizes.
func load(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	cfg, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	eng, err := rules.LoadFile("../../examples/rules.yaml", cfg)
	if err != nil {
		t.Fatal(err)
	}
	w := &world{cfg: cfg, st: memstore.New(), keyAt: map[string]string{}, byKey: map[string]core.Transaction{}}
	files, _ := filepath.Glob(filepath.Join(fixturesDir, "exports", "*.csv"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		acct, err := importer.DetectAccount(cfg, f)
		if err != nil {
			t.Fatal(err)
		}
		res, err := importer.Parse(cfg, acct, f, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		for _, tx := range res.Transactions {
			w.keyAt["exports/"+tx.SourceFile+":"+strconv.Itoa(tx.SourceLine)] = tx.Key
		}
		if _, err := importer.ImportFile(ctx, cfg, w.st, acct, f, data, time.Unix(0, 0)); err != nil {
			t.Fatal(err)
		}
	}
	dec, err := fixtures.LoadDecisions(filepath.Join(fixturesDir, "decisions.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range dec.Decisions {
		key, ok := w.keyAt[a.At]
		if !ok {
			t.Fatalf("decision at %s: no such row", a.At)
		}
		if err := w.st.SaveDecision(ctx, core.Decision{Key: key, Property: a.Property, Period: a.Period, Note: a.Note, DecidedAt: time.Unix(0, 0)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Run(ctx, cfg, eng, w.st); err != nil {
		t.Fatal(err)
	}
	all, _ := w.st.Transactions(ctx, store.Filter{})
	for _, tx := range all {
		w.byKey[tx.Key] = tx
	}
	return w
}

func golden(t *testing.T) [][]string {
	t.Helper()
	f, err := os.Open(filepath.Join(fixturesDir, "golden.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return recs[1:]
}

func TestPipelineMatchesGolden(t *testing.T) {
	w := load(t)
	var n, reviewN int
	for _, g := range golden(t) {
		loc := g[0] + ":" + g[1]
		tx := w.byKey[w.keyAt[loc]]
		wantProp, wantCat, wantPeriod := g[4], core.Category(g[5]), g[7]
		expectReview, reason := g[8] == "true", g[9]
		phase, _ := strconv.Atoi(g[11])

		if expectReview {
			reviewN++
			if !slices.Contains(tx.ReviewReasons, reason) {
				t.Errorf("%s (%s): review reasons %v, want %s", loc, g[12], tx.ReviewReasons, reason)
			}
			continue
		}
		n++
		if tx.NeedsReview() {
			t.Errorf("%s (%s): unexpectedly needs review: %v %s", loc, g[12], tx.ReviewReasons, tx.Detail)
		}
		if tx.Category != wantCat {
			t.Errorf("%s (%s): category %q, want %q", loc, g[12], tx.Category, wantCat)
		}
		if tx.Period != wantPeriod {
			t.Errorf("%s (%s): period %q, want %q", loc, g[12], tx.Period, wantPeriod)
		}
		if phase <= 1 && tx.Property != wantProp {
			t.Errorf("%s (%s): property %q (%s), want %q", loc, g[12], tx.Property, tx.PropertySource, wantProp)
		}
	}
	t.Logf("%d rows fully correct, %d expected-review rows flagged", n, reviewN)
}

func TestExportOfFixtures(t *testing.T) {
	w := load(t)
	all := make([]core.Transaction, 0, len(w.byKey))
	for _, tx := range w.byKey {
		all = append(all, tx)
	}
	find := func(rows []report.LedgerRow, sub string) *report.LedgerRow {
		for i := range rows {
			if strings.Contains(rows[i].Description, sub) || strings.Contains(rows[i].Notes, sub) {
				return &rows[i]
			}
		}
		return nil
	}

	// Period override: posted Jan 2026, belongs to Dec 2025.
	q4, q1 := core.Quarter{Year: 2025, Q: 4}, core.Quarter{Year: 2026, Q: 1}
	r := find(report.Ledger(w.cfg, all, q4, "SP"), "For Dec 2025")
	if r == nil || r.Notes != "For Dec 2025 (posted 01/06/2026); For Dec 2025" {
		t.Errorf("2025Q4 SP ledger should hold the overridden row with its notes, got %+v", r)
	}
	for _, row := range report.Ledger(w.cfg, all, q1, "SP") {
		if strings.Contains(row.Notes, "For Dec 2025") {
			t.Error("overridden row must not appear in 2026Q1")
		}
	}

	// Cross-property: SP checking paid WW's plumber.
	q2 := core.Quarter{Year: 2026, Q: 2}
	if r := find(report.Ledger(w.cfg, all, q2, "WW"), "Ace Plumbing"); r == nil || !strings.HasPrefix(r.Notes, "Paid by SP (Chase 0101)") || r.Source != "Chase 0101" {
		t.Errorf("WW 2026Q2 should hold the plumbing bill paid by SP, got %+v", r)
	}
	// SP's ledger gets a generated mirror line instead: Due To/From, ignored.
	m := find(report.Ledger(w.cfg, all, q2, "SP"), "Ace Plumbing")
	if m == nil || !m.Generated || m.Category != core.DueToFrom || !m.Ignore || m.Notes != "For WW: Repair & Maintenance" || m.Source != "Chase 0101" {
		t.Errorf("SP 2026Q2 should hold a mirror line for the plumbing bill, got %+v", m)
	}
	spRows := report.Ledger(w.cfg, all, q2, "SP")
	var own core.Money
	for _, r := range spRows {
		if !r.Generated && r.Category.IsPnL() {
			own += r.Amount
		}
	}
	var spTotal core.Money
	for _, v := range report.Totals(spRows) {
		spTotal += v
	}
	if spTotal != own {
		t.Errorf("mirror lines must not count in totals: totals %d, own P&L rows %d", spTotal, own)
	}

	// FK has no rows in 2026Q2, and totals still list every category at zero.
	fk := report.Ledger(w.cfg, all, q2, "FK")
	if len(fk) != 0 {
		t.Errorf("FK 2026Q2 should be empty, got %d rows", len(fk))
	}
	if tot := report.Totals(fk); len(tot) != len(core.PnLCategories) {
		t.Errorf("totals should list all %d categories", len(core.PnLCategories))
	}

	// Payments and transfers are ignored and never reach totals.
	sp := report.Ledger(w.cfg, all, q1, "SP")
	var sum core.Money
	for _, row := range sp {
		if row.Category == core.Payment && !row.Ignore {
			t.Error("payment rows must be Ignore=TRUE")
		}
		if row.Category.IsPnL() {
			sum += row.Amount
		}
	}
	var tot core.Money
	for _, v := range report.Totals(sp) {
		tot += v
	}
	if sum != tot {
		t.Errorf("totals %d != sum of P&L rows %d", tot, sum)
	}
}
