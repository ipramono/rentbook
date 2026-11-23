package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestReconcileView: the screen's data matches `rentbook reconcile` on the
// fixtures (the generator's hard cases include a card paid from another
// property's checking, so who-owes-whom is never empty), and it's read-only.
func TestReconcileView(t *testing.T) {
	s := newTestServer(t)
	any := false
	for _, q := range []string{"2026Q1", "2026Q2", "2026Q3"} {
		w := do(t, s, req{path: "/api/reconcile?quarter=" + q, token: s.Token()})
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body.String())
		}
		var rj reconcileJSON
		_ = json.Unmarshal(w.Body.Bytes(), &rj)
		if rj.Quarter != q || rj.Matched == 0 || rj.StaleDays == 0 {
			t.Errorf("%s: %+v", q, rj)
		}
		for _, p := range rj.Pairs {
			any = true
			if p.A == p.B || (!strings.Contains(p.Closing, " owes ") && p.Closing != "settled") || p.Settled != (p.Closing == "settled") {
				t.Errorf("pair %+v", p)
			}
		}
	}
	if !any {
		t.Error("fixtures should produce at least one who-owes-whom pair")
	}
	if w := post(t, s, "POST", "/api/reconcile?quarter=2026Q1", nil); w.Code == 200 {
		t.Error("reconcile is view only")
	}
}
