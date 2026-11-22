package report

import (
	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// Annual is property x quarter x P&L category for one year (SPEC.md §8.3).
type Annual struct {
	Year        int
	Totals      map[string][4]map[core.Category]core.Money // property -> quarter index -> category
	NeedsReview [4]int                                     // rows still needing review, per quarter
}

// BuildAnnual computes the annual summary from categorized transactions.
func BuildAnnual(cfg *config.Config, txns []core.Transaction, year int) Annual {
	a := Annual{Year: year, Totals: map[string][4]map[core.Category]core.Money{}}
	for _, p := range cfg.Properties {
		var qs [4]map[core.Category]core.Money
		for i := range qs {
			q := core.Quarter{Year: year, Q: i + 1}
			qs[i] = Totals(Ledger(cfg, txns, q, p.Code))
		}
		a.Totals[p.Code] = qs
	}
	for i := range a.NeedsReview {
		a.NeedsReview[i] = len(Unresolved(txns, core.Quarter{Year: year, Q: i + 1}))
	}
	return a
}

// LateItems returns rows posted in quarter q whose accounting period falls in
// an earlier quarter that is already closed (SPEC.md §3.2).
func LateItems(txns []core.Transaction, q core.Quarter, closed map[string]bool) []core.Transaction {
	var out []core.Transaction
	for _, t := range txns {
		posted, err := core.QuarterOf(t.Date.Format(core.PeriodLayout))
		if err != nil || posted != q {
			continue
		}
		belongs, err := core.QuarterOf(t.Period)
		if err != nil || belongs == q || !closed[belongs.String()] {
			continue
		}
		out = append(out, t)
	}
	return out
}
