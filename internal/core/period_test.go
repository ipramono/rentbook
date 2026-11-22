package core

import "testing"

func TestQuarter(t *testing.T) {
	q, err := ParseQuarter("2026q3")
	if err != nil || q != (Quarter{2026, 3}) || q.String() != "2026Q3" {
		t.Fatalf("ParseQuarter = %v, %v", q, err)
	}
	for _, bad := range []string{"2026Q5", "2026", "Q3", "26Q3", "2026Q0", "x"} {
		if _, err := ParseQuarter(bad); err == nil {
			t.Errorf("ParseQuarter(%q) should fail", bad)
		}
	}
	if !q.Contains("2026-07") || !q.Contains("2026-09") || q.Contains("2026-10") || q.Contains("2025-08") || q.Contains("bad") {
		t.Error("Contains wrong")
	}
	if p, _ := QuarterOf("2025-12"); p != (Quarter{2025, 4}) {
		t.Errorf("QuarterOf = %v", p)
	}
	if !ValidPeriod("2025-12") || ValidPeriod("2025-13") || ValidPeriod("2025-1") {
		t.Error("ValidPeriod wrong")
	}
}

func TestSecurityDepositIsPickableAndIgnored(t *testing.T) {
	if !SecurityDeposit.Valid() || SecurityDeposit.IsPnL() || !SecurityDeposit.Ignored() {
		t.Error("Security Deposit must be a valid, ignored, non-P&L category")
	}
	found := false
	for _, c := range Pickable() {
		if c == DueToFrom {
			t.Error("Due To/From must never be pickable")
		}
		found = found || c == SecurityDeposit
	}
	if !found {
		t.Error("Security Deposit must be pickable")
	}
}
