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
	Decided      int                  // rows whose category or property came from an owner decision
	Approximate  int                  // property chosen by a tolerance window, not an exact amount
	AIApplied    int                  // category from an AI suggestion above the threshold
	LatestByAcct map[string]time.Time // across all data
	FirstByAcct  map[string]time.Time // across all data
	qFirst       map[string]time.Time // within this quarter
	qLast        map[string]time.Time // within this quarter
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
	s := Status{Quarter: q, ByProperty: map[string]int{}, ByReason: map[string]int{}, LatestByAcct: map[string]time.Time{}, FirstByAcct: map[string]time.Time{},
		qFirst: map[string]time.Time{}, qLast: map[string]time.Time{}}
	s.QuarterEnd = time.Date(q.Year, time.Month(q.Q*3), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, -1)
	for _, t := range txns {
		if f, ok := s.FirstByAcct[t.AccountID]; !ok || t.Date.Before(f) {
			s.FirstByAcct[t.AccountID] = t.Date
		}
		if t.Date.After(s.LatestByAcct[t.AccountID]) {
			s.LatestByAcct[t.AccountID] = t.Date
		}
		if posted, err := core.QuarterOf(t.Date.Format(core.PeriodLayout)); err == nil && posted == q {
			if f, ok := s.qFirst[t.AccountID]; !ok || t.Date.Before(f) {
				s.qFirst[t.AccountID] = t.Date
			}
			if t.Date.After(s.qLast[t.AccountID]) {
				s.qLast[t.AccountID] = t.Date
			}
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
	b.WriteString("imported data per account:\n")
	for _, a := range cfg.Accounts {
		c := s.AccountCoverage(a.ID, time.Now())
		mark := ""
		if c.State != CoverageOK {
			mark = "  <- "
		}
		fmt.Fprintf(&b, "  %-12s %-12s %s%s\n", a.ID, a.SourceLabel, mark, c.Detail)
	}
	return b.String()
}

// Account coverage states for one quarter.
const (
	CoverageOK      = "ok"      // imported data spans the quarter
	CoverageQuiet   = "quiet"   // spans it, but the last row is well before its end
	CoverageMissing = "missing" // part of the quarter has no imported data
	CoverageNone    = "none"    // nothing imported for this account at all
)

// AccountCoverage tells whether an account's imported data covers the
// quarter. For the current quarter, "now" stands in for its end.
type AccountCoverage struct {
	State  string
	Detail string
}

// AccountCoverage classifies an account for this quarter. Only certainty
// makes a quarter incomplete: no rows of the account posted in it at all.
// Exports carry no date range, so a quiet start or end is only a note.
func (s Status) AccountCoverage(id string, now time.Time) AccountCoverage {
	if _, ok := s.FirstByAcct[id]; !ok {
		return AccountCoverage{CoverageNone, "nothing imported for this account"}
	}
	start := s.QuarterEnd.AddDate(0, -3, 1)
	if now.Before(start) {
		return AccountCoverage{CoverageOK, "quarter not started"}
	}
	end := s.QuarterEnd
	if now.Before(end) {
		end = now
	}
	first, ok := s.qFirst[id]
	if !ok {
		return AccountCoverage{CoverageMissing, "no transactions imported for this quarter"}
	}
	last := s.qLast[id]
	switch {
	case last.Before(end.AddDate(0, 0, -7)):
		return AccountCoverage{CoverageQuiet, fmt.Sprintf("last transaction %s (quiet account, or the export ends early)", last.Format("01/02/2006"))}
	case first.After(start.AddDate(0, 0, 14)):
		return AccountCoverage{CoverageQuiet, fmt.Sprintf("first transaction %s (quiet account, or the export starts late)", first.Format("01/02/2006"))}
	}
	return AccountCoverage{CoverageOK, fmt.Sprintf("%s to %s", first.Format("01/02/2006"), last.Format("01/02/2006"))}
}
