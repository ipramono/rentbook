package core

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// PeriodLayout is the accounting-month format, e.g. "2026-07".
const PeriodLayout = "2006-01"

// Quarter is a calendar quarter (SPEC.md §3.2).
type Quarter struct {
	Year int
	Q    int // 1..4
}

// ParseQuarter parses "2026Q3" (case-insensitive).
func ParseQuarter(s string) (Quarter, error) {
	y, q, ok := strings.Cut(strings.ToUpper(strings.TrimSpace(s)), "Q")
	year, err1 := strconv.Atoi(y)
	n, err2 := strconv.Atoi(q)
	if !ok || err1 != nil || err2 != nil || n < 1 || n > 4 || year < 2000 || year > 2100 {
		return Quarter{}, fmt.Errorf("invalid quarter %q (want e.g. 2026Q3)", s)
	}
	return Quarter{year, n}, nil
}

// QuarterOf returns the quarter containing an accounting period "YYYY-MM".
func QuarterOf(period string) (Quarter, error) {
	t, err := time.Parse(PeriodLayout, period)
	if err != nil {
		return Quarter{}, fmt.Errorf("invalid period %q (want YYYY-MM)", period)
	}
	return Quarter{t.Year(), (int(t.Month())-1)/3 + 1}, nil
}

func (q Quarter) String() string { return fmt.Sprintf("%dQ%d", q.Year, q.Q) }

// Contains reports whether the accounting period "YYYY-MM" falls in q.
func (q Quarter) Contains(period string) bool {
	p, err := QuarterOf(period)
	return err == nil && p == q
}

// ValidPeriod reports whether s is a well-formed "YYYY-MM".
func ValidPeriod(s string) bool {
	_, err := time.Parse(PeriodLayout, s)
	return err == nil && len(s) == 7
}
