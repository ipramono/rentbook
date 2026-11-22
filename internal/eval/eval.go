// Package eval scores the categorization pipeline against the fixture
// generator's golden labels (SPEC.md §12). It runs on an in-memory store.
package eval

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/fixtures"
	"github.com/ipramono/rentbook/internal/importer"
	"github.com/ipramono/rentbook/internal/reconcile"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store"
	"github.com/ipramono/rentbook/internal/store/memstore"
)

// Metric is a correct/total count.
type Metric struct{ OK, N int }

// Rate returns OK/N, or 1 when N is 0.
func (m Metric) Rate() float64 {
	if m.N == 0 {
		return 1
	}
	return float64(m.OK) / float64(m.N)
}

func (m Metric) String() string { return fmt.Sprintf("%d/%d (%.1f%%)", m.OK, m.N, 100*m.Rate()) }

// Report is the outcome of an evaluation.
type Report struct {
	Rows            int
	Category        Metric // rows not expected in review: category right
	Property        Metric // same rows, golden phase <= evaluated phase: property right
	Period          Metric // same rows: accounting month right
	ReviewRecall    Metric // expected-review rows that the tool flagged
	ReviewRate      Metric // rows the tool flagged / all rows (lower is better)
	FalseConfident  int    // rows NOT flagged whose category or property is wrong
	Failures        []string
	DedupeConflicts int    // golden txn_ids that got different keys, or keys shared by different txn_ids
	CrossProp       Metric // expected cross-property entries reproduced (phase >= 3)
	CrossExtra      int    // cross-property entries the tool produced that the generator didn't expect
}

// Pass reports whether the report meets the CI bar: 100% category and
// property accuracy, every expected-review row flagged, no false-confident
// rows, and dedupe consistent with the generator.
func (r Report) Pass() bool {
	return r.Category.OK == r.Category.N && r.Property.OK == r.Property.N && r.Period.OK == r.Period.N &&
		r.ReviewRecall.OK == r.ReviewRecall.N && r.FalseConfident == 0 && r.DedupeConflicts == 0 &&
		r.CrossProp.OK == r.CrossProp.N && r.CrossExtra == 0
}

// Run imports every export under dir/exports, replays dir/decisions.yaml,
// categorizes, and compares with dir/golden.csv. Property is scored only for
// golden rows whose phase is <= phase.
func Run(ctx context.Context, cfg *config.Config, eng *rules.Engine, dir string, phase int) (Report, error) {
	st := memstore.New()
	keyAt := map[string]string{}
	files, err := filepath.Glob(filepath.Join(dir, "exports", "*.csv"))
	if err != nil {
		return Report{}, err
	}
	if len(files) == 0 {
		return Report{}, fmt.Errorf("eval: no exports under %s", dir)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return Report{}, err
		}
		acct, err := importer.DetectAccount(cfg, f)
		if err != nil {
			return Report{}, err
		}
		res, err := importer.Parse(cfg, acct, f, bytes.NewReader(data))
		if err != nil {
			return Report{}, err
		}
		for _, t := range res.Transactions {
			keyAt["exports/"+t.SourceFile+":"+strconv.Itoa(t.SourceLine)] = t.Key
		}
		if _, err := importer.ImportFile(ctx, cfg, st, acct, f, data, time.Unix(0, 0)); err != nil {
			return Report{}, err
		}
	}
	dec, err := fixtures.LoadDecisions(filepath.Join(dir, "decisions.yaml"))
	if err != nil {
		return Report{}, err
	}
	for _, a := range dec.Decisions {
		key, ok := keyAt[a.At]
		if !ok {
			return Report{}, fmt.Errorf("eval: decision at %s: no such row", a.At)
		}
		if err := st.SaveDecision(ctx, core.Decision{Key: key, Property: a.Property, Period: a.Period, Note: a.Note, DecidedAt: time.Unix(0, 0)}); err != nil {
			return Report{}, err
		}
	}
	if _, err := categorize.Run(ctx, cfg, eng, st); err != nil {
		return Report{}, err
	}
	all, err := st.Transactions(ctx, store.Filter{})
	if err != nil {
		return Report{}, err
	}
	byKey := make(map[string]core.Transaction, len(all))
	for _, t := range all {
		byKey[t.Key] = t
	}

	gf, err := os.Open(filepath.Join(dir, "golden.csv"))
	if err != nil {
		return Report{}, err
	}
	defer func() { _ = gf.Close() }()
	recs, err := csv.NewReader(gf).ReadAll()
	if err != nil {
		return Report{}, err
	}
	if len(recs) < 2 || !slices.Equal(recs[0], fixtures.GoldenHeader) {
		return Report{}, fmt.Errorf("eval: unexpected golden.csv header")
	}

	var r Report
	fail := func(format string, args ...any) {
		if len(r.Failures) < 50 {
			r.Failures = append(r.Failures, fmt.Sprintf(format, args...))
		}
	}
	keyOfTxn, txnOfKey := map[string]string{}, map[string]string{}
	seen := map[string]bool{} // score each transaction once, even if it appears in two exports
	for _, g := range recs[1:] {
		loc, txnID := g[0]+":"+g[1], g[2]
		key, ok := keyAt[loc]
		if !ok {
			return Report{}, fmt.Errorf("eval: golden row %s was not imported", loc)
		}
		if k, ok := keyOfTxn[txnID]; ok && k != key {
			r.DedupeConflicts++
			fail("%s: transaction %s got two keys (overlap not deduped)", loc, txnID)
		}
		if id, ok := txnOfKey[key]; ok && id != txnID {
			r.DedupeConflicts++
			fail("%s: transactions %s and %s collapsed into one", loc, id, txnID)
		}
		keyOfTxn[txnID], txnOfKey[key] = key, txnID
		if seen[txnID] {
			continue
		}
		seen[txnID] = true

		t := byKey[key]
		wantProp, wantCat, wantPeriod := g[4], core.Category(g[5]), g[7]
		expectReview, reason, tag := g[8] == "true", g[9], g[12]
		gPhase, _ := strconv.Atoi(g[11])
		r.Rows++
		r.ReviewRate.N++
		if t.NeedsReview() {
			r.ReviewRate.OK++
		}
		if expectReview {
			r.ReviewRecall.N++
			if slices.Contains(t.ReviewReasons, reason) {
				r.ReviewRecall.OK++
			} else {
				fail("%s [%s]: expected review (%s), got %v", loc, tag, reason, t.ReviewReasons)
			}
			continue
		}
		wrong := false
		r.Category.N++
		if t.Category == wantCat {
			r.Category.OK++
		} else {
			wrong = true
			fail("%s [%s]: category %q, want %q", loc, tag, t.Category, wantCat)
		}
		r.Period.N++
		if t.Period == wantPeriod {
			r.Period.OK++
		} else {
			fail("%s [%s]: period %s, want %s", loc, tag, t.Period, wantPeriod)
		}
		if gPhase <= phase {
			r.Property.N++
			if t.Property == wantProp {
				r.Property.OK++
			} else {
				wrong = true
				fail("%s [%s]: property %s, want %s", loc, tag, t.Property, wantProp)
			}
		}
		if wrong && !t.NeedsReview() {
			r.FalseConfident++
		}
	}
	if phase >= 3 {
		if err := r.crossProp(cfg, all, dir); err != nil {
			return Report{}, err
		}
	}
	return r, nil
}

// crossProp compares the tool's cross-property ledger with the generator's
// own expectations in golden-crossprop.csv.
func (r *Report) crossProp(cfg *config.Config, all []core.Transaction, dir string) error {
	f, err := os.Open(filepath.Join(dir, "golden-crossprop.csv"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return err
	}
	if len(recs) == 0 || !slices.Equal(recs[0], fixtures.CrossHeader) {
		return fmt.Errorf("eval: unexpected golden-crossprop.csv header")
	}
	asOf := time.Time{}
	for _, t := range all {
		if t.Date.After(asOf) {
			asOf = t.Date
		}
	}
	got := map[string]int{}
	for _, e := range reconcile.DueToFrom(cfg, all, asOf).Entries {
		got[strings.Join([]string{e.Date.Format("2006-01-02"), e.Kind, e.OwedBy, e.OwedTo, e.Amount.BankString()}, "|")]++
	}
	for _, g := range recs[1:] {
		k := strings.Join(g[:5], "|")
		r.CrossProp.N++
		if got[k] > 0 {
			r.CrossProp.OK++
			got[k]--
		} else if len(r.Failures) < 50 {
			r.Failures = append(r.Failures, "cross-property entry not reproduced: "+k+" ("+g[5]+")")
		}
	}
	for k, n := range got {
		if n > 0 {
			r.CrossExtra += n
			if len(r.Failures) < 50 {
				r.Failures = append(r.Failures, "unexpected cross-property entry: "+k)
			}
		}
	}
	return nil
}

// String renders the report for the terminal.
func (r Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "rows evaluated:      %d\n", r.Rows)
	fmt.Fprintf(&b, "category accuracy:   %s\n", r.Category)
	fmt.Fprintf(&b, "property accuracy:   %s\n", r.Property)
	fmt.Fprintf(&b, "period accuracy:     %s\n", r.Period)
	fmt.Fprintf(&b, "review recall:       %s  (expected-review rows flagged)\n", r.ReviewRecall)
	fmt.Fprintf(&b, "review-queue rate:   %s  (rows sent to review)\n", r.ReviewRate)
	fmt.Fprintf(&b, "false-confident:     %d  (wrong and not flagged)\n", r.FalseConfident)
	fmt.Fprintf(&b, "dedupe conflicts:    %d\n", r.DedupeConflicts)
	if r.CrossProp.N > 0 {
		fmt.Fprintf(&b, "cross-property:      %s  (+%d unexpected)\n", r.CrossProp, r.CrossExtra)
	}
	for _, f := range r.Failures {
		fmt.Fprintf(&b, "  FAIL %s\n", f)
	}
	if r.Pass() {
		b.WriteString("PASS\n")
	} else {
		b.WriteString("FAIL\n")
	}
	return b.String()
}
