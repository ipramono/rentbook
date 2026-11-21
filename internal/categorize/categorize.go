// Package categorize applies the pipeline of SPEC.md §5 to stored
// transactions: owner decision > property rules > category rules > review.
package categorize

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store"
)

// Apply returns t with its categorization fields set. d may be nil.
// It is pure: same inputs, same result.
func Apply(cfg *config.Config, eng *rules.Engine, t core.Transaction, d *core.Decision) core.Transaction {
	acct, _ := cfg.Account(t.AccountID)
	in := rules.Input{AccountID: t.AccountID, Amount: t.Amount, DescNorm: t.DescriptionNorm}

	t.Property, t.Category, t.PropertySource, t.CategorySource = "", "", "", ""
	t.Detail, t.Note, t.ReviewReasons = "", "", nil
	t.Period = t.Date.Format(core.PeriodLayout)
	var details []string

	// Property.
	switch {
	case d != nil && d.Property != "":
		t.Property, t.PropertySource = d.Property, "decision"
	default:
		p := eng.Property(in, acct.DefaultProperty)
		t.Property = p.Property
		t.PropertySource = "default"
		if p.RuleID != "" {
			t.PropertySource = "rule:" + p.RuleID
		}
		if p.Ambiguous {
			t.ReviewReasons = append(t.ReviewReasons, core.ReasonPropertyAmbiguous)
		}
		if p.Reason != "" {
			details = append(details, p.Reason)
		}
	}

	// Category.
	switch {
	case d != nil && d.Category != "":
		t.Category, t.CategorySource = d.Category, "decision"
	default:
		c := eng.Category(in)
		switch {
		case c.Decided():
			t.Category, t.CategorySource = c.Category, "rule:"+c.RuleID
		case len(c.Conflict) > 0:
			t.ReviewReasons = append(t.ReviewReasons, core.ReasonRuleConflict)
			details = append(details, "rules tie: "+strings.Join(c.Conflict, ", "))
		default:
			t.ReviewReasons = append(t.ReviewReasons, core.ReasonNoRule)
		}
	}

	if d != nil {
		if d.Period != "" {
			t.Period = d.Period
		}
		t.Note = d.Note
	}
	t.Detail = strings.Join(details, "; ")
	return t
}

// Summary reports what a run did.
type Summary struct {
	Total       int
	NeedsReview int
	ByReason    map[string]int
	Decided     int // rows with an owner decision
}

// Run categorizes every stored transaction and saves the results.
func Run(ctx context.Context, cfg *config.Config, eng *rules.Engine, st store.Store) (Summary, error) {
	txns, err := st.Transactions(ctx, store.Filter{})
	if err != nil {
		return Summary{}, err
	}
	decisions, err := st.Decisions(ctx)
	if err != nil {
		return Summary{}, err
	}
	sum := Summary{Total: len(txns), ByReason: map[string]int{}}
	out := make([]core.Transaction, len(txns))
	for i, t := range txns {
		var d *core.Decision
		if dec, ok := decisions[t.Key]; ok {
			d = &dec
			sum.Decided++
		}
		out[i] = Apply(cfg, eng, t, d)
		if out[i].NeedsReview() {
			sum.NeedsReview++
			for _, r := range out[i].ReviewReasons {
				sum.ByReason[r]++
			}
		}
	}
	if err := st.SaveCategorizations(ctx, out); err != nil {
		return Summary{}, err
	}
	return sum, nil
}

// String renders a one-line summary.
func (s Summary) String() string {
	if s.NeedsReview == 0 {
		return fmt.Sprintf("categorized %d transactions; none need review", s.Total)
	}
	reasons := make([]string, 0, len(s.ByReason))
	for r, n := range s.ByReason {
		reasons = append(reasons, fmt.Sprintf("%s: %d", r, n))
	}
	sort.Strings(reasons)
	return fmt.Sprintf("categorized %d transactions; %d need review (%s)", s.Total, s.NeedsReview, strings.Join(reasons, ", "))
}
