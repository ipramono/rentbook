package report

import (
	"time"

	"github.com/ipramono/rentbook/internal/core"
)

// LockedBy reports the closed quarter that locks a row booked in period
// (owner decision 2026-11-23: closing a quarter locks its rows until it is
// reopened). A row is locked when its period's quarter is closed, unless it
// was posted after that quarter: that is a late item, reported in the
// quarter it was posted in and still editable (SPEC.md §3.2).
func LockedBy(t core.Transaction, period string, closed map[string]time.Time) (string, bool) {
	pq, err := core.QuarterOf(period)
	if err != nil {
		return "", false
	}
	if _, ok := closed[pq.String()]; !ok {
		return "", false
	}
	posted, err := core.QuarterOf(t.Date.Format(core.PeriodLayout))
	if err != nil {
		return "", false
	}
	if posted.Year*4+posted.Q > pq.Year*4+pq.Q {
		return "", false // late item
	}
	return pq.String(), true
}
