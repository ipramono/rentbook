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
	"github.com/ipramono/rentbook/internal/reconcile"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store"
)

// ApproxPrefix starts the Detail of a row whose property came from a
// by_amount tolerance window rather than an exact amount.
const ApproxPrefix = "approximate amount: "

// Apply returns t with its categorization fields set. d (owner decision) and
// s (saved AI suggestion) may be nil. Precedence: decision > rules > AI.
// It is pure: same inputs, same result.
func Apply(cfg *config.Config, eng *rules.Engine, t core.Transaction, d *core.Decision, s *core.Suggestion) core.Transaction {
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
		if p.Approx {
			details = append(details, ApproxPrefix+p.Reason)
		} else if p.Reason != "" {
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
		case s != nil && s.Category.Valid() && s.Category != core.DueToFrom:
			note := fmt.Sprintf("%s (confidence %.2f): %s", s.Category, s.Confidence, s.Reason)
			t.Category = s.Category
			if s.Confidence >= cfg.AI.ThresholdOrDefault() {
				t.CategorySource = "ai:" + s.Model
				details = append(details, "ai: "+note)
			} else {
				t.CategorySource = "ai-suggested:" + s.Model
				t.ReviewReasons = append(t.ReviewReasons, core.ReasonAILowConfidence)
				details = append(details, "ai suggests "+note)
			}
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
	AIApplied   int // rows categorized by an AI suggestion above the threshold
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
	suggestions, err := st.Suggestions(ctx)
	if err != nil {
		return Summary{}, err
	}
	closed, err := st.ClosedQuarters(ctx)
	if err != nil {
		return Summary{}, err
	}
	sum := Summary{Total: len(txns), ByReason: map[string]int{}}
	out := make([]core.Transaction, len(txns))
	frozen := map[string]bool{}
	for i, t := range txns {
		// Rows of a closed quarter keep what was closed (owner decision
		// 2026-11-23): new rules and payment matching don't change them.
		if _, locked := report.LockedBy(t, t.Period, closed); locked && t.PropertySource != "" {
			out[i] = t
			frozen[t.Key] = true
			if _, ok := decisions[t.Key]; ok {
				sum.Decided++
			}
			if t.NeedsReview() {
				sum.NeedsReview++
				for _, r := range t.ReviewReasons {
					sum.ByReason[r]++
				}
			}
			continue
		}
		var d *core.Decision
		if dec, ok := decisions[t.Key]; ok {
			d = &dec
			sum.Decided++
		}
		var sg *core.Suggestion
		if s, ok := suggestions[t.Key]; ok {
			sg = &s
		}
		out[i] = Apply(cfg, eng, t, d, sg)
		if strings.HasPrefix(out[i].CategorySource, "ai:") {
			sum.AIApplied++
		}
		if out[i].NeedsReview() {
			sum.NeedsReview++
			for _, r := range out[i].ReviewReasons {
				sum.ByReason[r]++
			}
		}
	}
	// A matched card payment belongs to the property whose checking account
	// paid it (SPEC.md §6.2), unless the owner decided otherwise.
	owner := map[string]string{}
	for _, a := range cfg.Accounts {
		owner[a.ID] = a.DefaultProperty
	}
	byKey := map[string]int{}
	for i, t := range out {
		byKey[t.Key] = i
	}
	for _, m := range reconcile.MatchPayments(cfg, out).Matches {
		i := byKey[m.Card.Key]
		if out[i].PropertySource == "decision" || frozen[m.Card.Key] {
			continue
		}
		out[i].Property = owner[m.Checking.AccountID]
		out[i].PropertySource = "payment:" + m.Checking.AccountID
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
