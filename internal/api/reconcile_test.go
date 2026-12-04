package api

import (
	"encoding/json"
	"regexp"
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
			// Sentences name properties ("Property A owes ..."), not codes.
			if !p.Settled && !strings.HasPrefix(p.Closing, "Property ") {
				t.Errorf("closing %q should use property names", p.Closing)
			}
			for _, e := range p.Entries {
				if len(e.Keys) == 0 {
					t.Errorf("entry %+v has no rows to show", e)
				}
				for _, code := range []string{"SP", "WW", "FK"} {
					if regexp.MustCompile(`\b` + code + `\b`).MatchString(e.Note) {
						t.Errorf("entry note %q should use property names", e.Note)
					}
				}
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

func reconOf(t *testing.T, s *Server, q string) reconcileJSON {
	t.Helper()
	w := do(t, s, req{path: "/api/reconcile?quarter=" + q, token: s.Token()})
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", q, w.Code, w.Body.String())
	}
	var rj reconcileJSON
	_ = json.Unmarshal(w.Body.Bytes(), &rj)
	return rj
}

// TestExplainReconcileItem: an explained item stays listed with its note but
// no longer counts (screen and export), needs a note, can be undone, and is
// recorded in the session summary.
func TestExplainReconcileItem(t *testing.T) {
	s := newTestServer(t)
	var q string
	var item recRowJSON
	for _, qq := range []string{"2026Q1", "2026Q2", "2026Q3"} {
		rj := reconOf(t, s, qq)
		var nd []recRowJSON
		for _, n := range rj.NonDesignated {
			nd = append(nd, n.Card)
		}
		for _, l := range [][]recRowJSON{nd, rj.UnmatchedCard, rj.UnmatchedChecking, rj.UnpairedTransfers} {
			if len(l) > 0 && item.Key == "" {
				q, item = qq, l[0]
			}
		}
	}
	if item.Key == "" {
		t.Fatal("fixtures should have at least one unmatched item")
	}
	if item.Quarter != q {
		t.Errorf("item quarter %q, want %q", item.Quarter, q)
	}
	before := reconOf(t, s, q).Open
	issuesBefore := exportOf(t, s, q).Issues
	for name, body := range map[string]explainReq{
		"no note": {Key: item.Key, Note: "  "},
		"long":    {Key: item.Key, Note: strings.Repeat("x", 301)},
		"unknown": {Key: "nope", Note: "fine"},
	} {
		if w := post(t, s, "POST", "/api/reconcile/explain", body); w.Code < 400 {
			t.Errorf("%s: accepted", name)
		}
	}
	if w := post(t, s, "POST", "/api/reconcile/explain", explainReq{Key: item.Key, Note: "other side is in an account we don't import"}); w.Code != 200 {
		t.Fatalf("explain: %d %s", w.Code, w.Body.String())
	}
	after := reconOf(t, s, q)
	if after.Open != before-1 || exportOf(t, s, q).Issues != issuesBefore-1 {
		t.Errorf("open %d -> %d, issues %d -> %d", before, after.Open, issuesBefore, exportOf(t, s, q).Issues)
	}
	still := false
	var nd []recRowJSON
	for _, n := range after.NonDesignated {
		nd = append(nd, n.Card)
	}
	for _, l := range [][]recRowJSON{nd, after.UnmatchedCard, after.UnmatchedChecking, after.UnpairedTransfers} {
		for _, r := range l {
			if r.Key == item.Key && r.Explained != nil && r.Explained.Note == "other side is in an account we don't import" {
				still = true
			}
		}
	}
	if !still {
		t.Error("an explained item stays listed with its note")
	}
	if sj := summaryOf(t, s); !strings.Contains(strings.Join(sj.Events, "\n"), "marked as explained") {
		t.Errorf("session should record it: %v", sj.Events)
	}
	if w := post(t, s, "DELETE", "/api/reconcile/explain/"+item.Key, nil); w.Code != 200 {
		t.Fatalf("unexplain: %d", w.Code)
	}
	if got := reconOf(t, s, q).Open; got != before {
		t.Errorf("undo: open %d, want %d", got, before)
	}
}

// TestTransferNotDebt: explaining a row of a transfer between properties
// marks the entry not a debt (note shown) and settles the pair; undo restores it.
func TestTransferNotDebt(t *testing.T) {
	s := newTestServer(t)
	var key string
	var before string
	for _, p := range reconOf(t, s, "2026Q1").Pairs {
		for _, e := range p.Entries {
			if e.Kind == "transfer" && key == "" {
				key, before = e.Keys[0], p.A+p.B
			}
		}
	}
	if key == "" {
		t.Fatal("fixtures should have a transfer between properties in Q1")
	}
	if w := post(t, s, "POST", "/api/reconcile/explain", explainReq{Key: key, Note: "sold property's cash, not a debt"}); w.Code != 200 {
		t.Fatalf("explain: %d %s", w.Code, w.Body.String())
	}
	found := false
	for _, p := range reconOf(t, s, "2026Q1").Pairs {
		if p.A+p.B != before {
			continue
		}
		for _, e := range p.Entries {
			if e.Kind == "transfer" && e.Keys[0] == key {
				found = true
				if e.NotDebt == nil || e.NotDebt.Note == "" {
					t.Errorf("entry should be marked not a debt: %+v", e)
				}
			}
		}
		if !p.Settled {
			t.Errorf("pair should settle once its only transfer is not a debt: %+v", p)
		}
	}
	if !found {
		t.Error("the not-a-debt transfer should still be listed")
	}
	if w := post(t, s, "DELETE", "/api/reconcile/explain/"+key, nil); w.Code != 200 {
		t.Fatalf("undo: %d", w.Code)
	}
	for _, p := range reconOf(t, s, "2026Q1").Pairs {
		if p.A+p.B == before && p.Settled {
			t.Error("undo should restore the debt")
		}
	}
}
