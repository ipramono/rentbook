package api

import (
	"encoding/json"
	"testing"
)

// TestBulkDecision: several rows get the same category and property, each
// keeps its own month and note, flags resolve, and a locked or unknown row
// refuses the whole request.
func TestBulkDecision(t *testing.T) {
	s := newTestServer(t)
	cards := review(t, s, "quarter=2026Q1&filter=all").Cards
	a, b, c := cards[0], cards[1], cards[2]
	// b has its own month and note from an earlier decision; c is flagged.
	if w := post(t, s, "POST", "/api/decisions", decisionReq{Key: b.Key, Category: "Admin", Property: "SP", Period: "2025-12", Note: "for December"}); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := post(t, s, "POST", "/api/flags", map[string]string{"key": c.Key, "question": "whose is this?"}); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	for name, body := range map[string]bulkReq{
		"no rows":     {Category: "Utility", Property: "WW"},
		"due to/from": {Keys: []string{a.Key}, Category: "Due To/From Other Properties", Property: "WW"},
		"bad prop":    {Keys: []string{a.Key}, Category: "Utility", Property: "ZZ"},
		"unknown key": {Keys: []string{a.Key, "nope"}, Category: "Utility", Property: "WW"},
	} {
		if w := post(t, s, "POST", "/api/decisions/bulk", body); w.Code < 400 {
			t.Errorf("%s: accepted", name)
		}
	}
	if got := find(t, s, a.Key); got.Category == "Utility" && a.Category != "Utility" {
		t.Error("a refused bulk request must not change anything")
	}

	w := post(t, s, "POST", "/api/decisions/bulk", bulkReq{Keys: []string{a.Key, b.Key, c.Key, a.Key}, Category: "Utility", Property: "WW"})
	if w.Code != 200 {
		t.Fatalf("bulk: %d %s", w.Code, w.Body.String())
	}
	var res bulkResp
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if len(res.Cards) != 3 {
		t.Fatalf("want 3 updated cards, got %d", len(res.Cards))
	}
	for _, k := range []string{a.Key, b.Key, c.Key} {
		if got := find(t, s, k); got.Category != "Utility" || got.Property != "WW" || got.CategorySource != "decision" {
			t.Errorf("%s: %s %s %s", k, got.Category, got.Property, got.CategorySource)
		}
	}
	if got := find(t, s, b.Key); got.Period != "2025-12" || got.Note != "for December" {
		t.Errorf("b should keep its month and note: %s %q", got.Period, got.Note)
	}
	if got := find(t, s, c.Key); got.Note != "Discussed: whose is this?" {
		t.Errorf("flag question should move into the note: %q", got.Note)
	}
	if rv := review(t, s, "quarter=2026Q1&filter=flagged"); len(rv.Cards) != 0 {
		t.Error("deciding resolves the flag")
	}
	// Locked rows refuse the request.
	for _, cd := range review(t, s, "quarter=2026Q1").Cards {
		_ = post(t, s, "POST", "/api/decisions", decisionReq{Key: cd.Key, Category: "Admin", Property: "SP"})
	}
	if w := post(t, s, "POST", "/api/quarters/2026Q1/close", nil); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := post(t, s, "POST", "/api/decisions/bulk", bulkReq{Keys: []string{a.Key}, Category: "Admin", Property: "SP"}); w.Code != 409 {
		t.Errorf("closed quarter: %d", w.Code)
	}
}
