package report

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// Status summarizes one quarter for `rentbook status`.
type Status struct {
	Quarter      core.Quarter
	Total        int
	ByProperty   map[string]int
	NeedsReview  int
	ByReason     map[string]int
	Decided      int // rows whose category or property came from an owner decision
	Approximate  int // property chosen by a tolerance window, not an exact amount
	AIApplied    int // category from an AI suggestion above the threshold
	LatestByAcct map[string]time.Time
	QuarterEnd   time.Time
	ClosedAt     time.Time // zero if open
}

// LatestQuarter returns the quarter of the latest accounting period present.
func LatestQuarter(txns []core.Transaction) (core.Quarter, bool) {
	latest := ""
	for _, t := range txns {
		if t.Period > latest {
			latest = t.Period
		}
	}
	if latest == "" {
		return core.Quarter{}, false
	}
	q, err := core.QuarterOf(latest)
	return q, err == nil
}

// BuildStatus computes the status of quarter q. approxPrefix identifies
// approximate property matches in Transaction.Detail.
func BuildStatus(cfg *config.Config, txns []core.Transaction, q core.Quarter, approxPrefix string) Status {
	s := Status{Quarter: q, ByProperty: map[string]int{}, ByReason: map[string]int{}, LatestByAcct: map[string]time.Time{}}
	s.QuarterEnd = time.Date(q.Year, time.Month(q.Q*3), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, -1)
	for _, t := range txns {
		if t.Date.After(s.LatestByAcct[t.AccountID]) {
			s.LatestByAcct[t.AccountID] = t.Date
		}
	}
	for _, t := range InQuarter(txns, q) {
		s.Total++
		s.ByProperty[t.Property]++
		if t.NeedsReview() {
			s.NeedsReview++
			for _, r := range t.ReviewReasons {
				s.ByReason[r]++
			}
		}
		if t.CategorySource == "decision" || t.PropertySource == "decision" {
			s.Decided++
		}
		if strings.HasPrefix(t.CategorySource, "ai:") {
			s.AIApplied++
		}
		if strings.Contains(t.Detail, approxPrefix) {
			s.Approximate++
		}
	}
	return s
}

// Format renders the status. Accounts whose data ends well before the
// quarter's end are flagged: their export is probably incomplete.
func (s Status) Format(cfg *config.Config) string {
	var b strings.Builder
	var props []string
	for _, p := range cfg.Properties {
		props = append(props, fmt.Sprintf("%s %d", p.Code, s.ByProperty[p.Code]))
	}
	state := "open"
	if !s.ClosedAt.IsZero() {
		state = "closed " + s.ClosedAt.Format("01/02/2006")
	}
	fmt.Fprintf(&b, "%s (%s): %d transactions (%s)\n", s.Quarter, state, s.Total, strings.Join(props, " · "))
	if s.NeedsReview == 0 {
		b.WriteString("needs review:        0\n")
	} else {
		var rs []string
		for r, n := range s.ByReason {
			rs = append(rs, fmt.Sprintf("%s %d", r, n))
		}
		sort.Strings(rs)
		fmt.Fprintf(&b, "needs review:        %d (%s) -> rentbook review --quarter %s\n", s.NeedsReview, strings.Join(rs, ", "), s.Quarter)
	}
	fmt.Fprintf(&b, "owner decisions:     %d\n", s.Decided)
	fmt.Fprintf(&b, "approximate amounts: %d (property chosen by a tolerance window)\n", s.Approximate)
	fmt.Fprintf(&b, "AI-categorized:      %d\n", s.AIApplied)
	b.WriteString("last transaction per account:\n")
	for _, a := range cfg.Accounts {
		last, ok := s.LatestByAcct[a.ID]
		switch {
		case !ok:
			fmt.Fprintf(&b, "  %-12s %-12s no data imported\n", a.ID, a.SourceLabel)
		case last.Before(s.QuarterEnd.AddDate(0, 0, -7)):
			fmt.Fprintf(&b, "  %-12s %-12s %s  <- %d days before %s ends: quiet account, or an incomplete export?\n",
				a.ID, a.SourceLabel, last.Format("01/02/2006"), int(s.QuarterEnd.Sub(last).Hours()/24), s.Quarter)
		default:
			fmt.Fprintf(&b, "  %-12s %-12s %s\n", a.ID, a.SourceLabel, last.Format("01/02/2006"))
		}
	}
	return b.String()
}
