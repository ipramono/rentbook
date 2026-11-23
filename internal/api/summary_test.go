package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func summaryOf(t *testing.T, s *Server) summaryJSON {
	t.Helper()
	w := do(t, s, req{path: "/api/summary", token: s.Token()})
	if w.Code != 200 {
		t.Fatalf("summary: %d %s", w.Code, w.Body.String())
	}
	var sj summaryJSON
	_ = json.Unmarshal(w.Body.Bytes(), &sj)
	return sj
}

// TestSessionSummary: decisions (single and bulk) with before/after, a
// resolved flag, rules added, open flags, totals that changed, and the
// copyable text, all since the server started.
func TestSessionSummary(t *testing.T) {
	s := newTestServer(t)
	if sj := summaryOf(t, s); len(sj.Decisions) != 0 || len(sj.Totals) != 0 || !strings.Contains(sj.Text, "Decisions (0)") {
		t.Fatalf("a fresh session should be empty: %+v", sj)
	}
	open := review(t, s, "quarter=2026Q1").Cards
	all := review(t, s, "quarter=2026Q1&filter=all").Cards
	var plain, other cardJSON
	for _, c := range all {
		if len(c.Reasons) == 0 && c.Category != "Utility" && c.Amount.Cents < 0 && plain.Key == "" {
			plain = c
		} else if len(c.Reasons) == 0 && c.Key != plain.Key && other.Key == "" {
			other = c
		}
	}
	_ = post(t, s, "POST", "/api/flags", map[string]string{"key": open[0].Key, "question": "ask the partners"})
	_ = post(t, s, "POST", "/api/flags", map[string]string{"key": other.Key, "question": "still unsure"})
	if w := post(t, s, "POST", "/api/decisions", decisionReq{Key: open[0].Key, Category: "Admin", Property: "SP", Note: "agreed"}); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := post(t, s, "POST", "/api/decisions/bulk", bulkReq{Keys: []string{plain.Key}, Category: "Utility", Property: plain.Property}); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	// Deciding the same row twice is one entry with the first "before".
	if w := post(t, s, "POST", "/api/decisions", decisionReq{Key: plain.Key, Category: "Utility", Property: plain.Property, Note: "second look"}); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	sj := summaryOf(t, s)
	if len(sj.Decisions) != 2 {
		t.Fatalf("want 2 decisions, got %+v", sj.Decisions)
	}
	first, second := sj.Decisions[0], sj.Decisions[1]
	if !strings.HasPrefix(first.Before, "needed review") || first.After != "Admin · SP" || first.Flag != "ask the partners" || first.Quarter != "2026Q1" {
		t.Errorf("first: %+v", first)
	}
	if second.Before != plain.Category+" · "+plain.Property || second.Note != "second look" {
		t.Errorf("second: %+v", second)
	}
	if len(sj.OpenFlags) != 1 || sj.OpenFlags[0].Question != "still unsure" {
		t.Errorf("open flags: %+v", sj.OpenFlags)
	}
	found := false
	for _, tt := range sj.Totals {
		if tt.Quarter == "2026Q1" && tt.Property == plain.Property && tt.Category == "Utility" && tt.Change.Cents == plain.Amount.Cents {
			found = true
		}
	}
	if !found {
		t.Errorf("Utility total should change by the moved row's amount: %+v", sj.Totals)
	}
	for _, want := range []string{"Decisions (2)", "Admin · SP", "Still open for discussion (1)", "still unsure", "Totals that changed"} {
		if !strings.Contains(sj.Text, want) {
			t.Errorf("copy text missing %q:\n%s", want, sj.Text)
		}
	}
}
