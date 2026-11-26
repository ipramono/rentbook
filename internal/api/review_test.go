package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func post(t *testing.T, s *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
	r.Host = "localhost:" + strconv.Itoa(port)
	r.Header.Set(TokenHeader, s.Token())
	r.Header.Set("Origin", "http://localhost:"+strconv.Itoa(port))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func review(t *testing.T, s *Server, query string) reviewJSON {
	t.Helper()
	w := do(t, s, req{path: "/api/review?" + query, token: s.Token()})
	if w.Code != 200 {
		t.Fatalf("review %s: %d %s", query, w.Code, w.Body.String())
	}
	var rv reviewJSON
	_ = json.Unmarshal(w.Body.Bytes(), &rv)
	return rv
}

// withRulesCopy points the server at a temp copy of the example rules.
func withRulesCopy(t *testing.T, s *Server) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "rules.yaml")
	b, _ := os.ReadFile("../../examples/rules.yaml")
	_ = os.WriteFile(p, b, 0o600)
	s.opt.RulesPath = p
	return p
}

func TestReviewQueueAndFilters(t *testing.T) {
	s := newTestServer(t)
	rv := review(t, s, "quarter=2026Q1")
	if rv.Needs != 2 || len(rv.Cards) != 2 || rv.All < 80 || rv.Filter != "needs" {
		t.Fatalf("needs queue = %d cards, %+v", len(rv.Cards), rv)
	}
	if rv.Cards[0].Description != "CHECK 1043" || rv.Cards[0].Reasons[0] != "no_rule" { // sorted by date
		t.Errorf("first card = %+v", rv.Cards[0])
	}
	if all := review(t, s, "quarter=2026Q1&filter=all&property=FK"); len(all.Cards) != 4 {
		t.Errorf("FK rows in Q1 = %d, want 4", len(all.Cards))
	}
	if r := review(t, s, "quarter=2026Q1&reason=rule_conflict"); len(r.Cards) != 1 || !strings.Contains(r.Cards[0].Description, "COSTCO") {
		t.Errorf("reason filter = %+v", r.Cards)
	}
	for _, c := range rv.Categories {
		if c == "Due To/From Other Properties" {
			t.Error("Due To/From must not be pickable")
		}
	}
	if w := do(t, s, req{path: "/api/review?filter=weird", token: s.Token()}); w.Code != 400 {
		t.Errorf("bad filter: %d", w.Code)
	}
}

func TestDecisionProposalAndRule(t *testing.T) {
	s := newTestServer(t)
	rulesPath := withRulesCopy(t, s)
	q3 := review(t, s, "quarter=2026Q3&reason=no_rule")
	if len(q3.Cards) != 1 || !strings.HasPrefix(q3.Cards[0].Description, "ZEPHYR") {
		t.Fatalf("Q3 unknown vendor = %+v", q3.Cards)
	}
	card := q3.Cards[0]
	w := post(t, s, "POST", "/api/decisions", decisionReq{Key: card.Key, Category: "Admin", Property: card.Property, Note: "registered agent"})
	if w.Code != 200 {
		t.Fatalf("decision: %d %s", w.Code, w.Body.String())
	}
	var dr decisionResp
	_ = json.Unmarshal(w.Body.Bytes(), &dr)
	if dr.Card.Category != "Admin" || dr.Card.CategorySource != "decision" || len(dr.Card.Reasons) != 0 || dr.Card.Note != "registered agent" {
		t.Errorf("decided card = %+v", dr.Card)
	}
	if len(dr.Proposals) != 1 || dr.Proposals[0].Match != "ZEPHYR HOLDINGS" || dr.Proposals[0].Kind != "category" {
		t.Fatalf("proposals = %+v", dr.Proposals)
	}
	if after := review(t, s, "quarter=2026Q3"); after.Needs != 1 {
		t.Errorf("Q3 needs after deciding = %d, want 1", after.Needs)
	}

	// Edit the pattern: must appear in the description.
	if w := post(t, s, "POST", "/api/rules/preview", ruleReq{Key: card.Key, Kind: "category", Match: "nowhere", Category: "Admin"}); w.Code != 400 {
		t.Errorf("foreign pattern: %d", w.Code)
	}
	w = post(t, s, "POST", "/api/rules/preview", ruleReq{Key: card.Key, Kind: "category", Match: "zephyr", Category: "Admin"})
	var pv proposalJSON
	_ = json.Unmarshal(w.Body.Bytes(), &pv)
	if w.Code != 200 || pv.Match != "ZEPHYR" {
		t.Errorf("preview: %d %+v", w.Code, pv)
	}
	w = post(t, s, "POST", "/api/rules", ruleReq{Key: card.Key, Kind: "category", Match: "ZEPHYR HOLDINGS", Category: "Admin"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "ZEPHYR HOLDINGS") {
		t.Fatalf("add rule: %d %s", w.Code, w.Body.String())
	}
	data, _ := os.ReadFile(rulesPath)
	if !strings.Contains(string(data), `{ match: "ZEPHYR HOLDINGS", category: "Admin" }   # added in the review UI `) {
		t.Errorf("rule not written:\n%s", data)
	}
}

func TestDecisionValidation(t *testing.T) {
	s := newTestServer(t)
	card := review(t, s, "quarter=2026Q1").Cards[0]
	for name, d := range map[string]decisionReq{
		"no category":  {Key: card.Key, Property: "SP"},
		"due to/from":  {Key: card.Key, Category: "Due To/From Other Properties", Property: "SP"},
		"bad property": {Key: card.Key, Category: "Admin", Property: "ZZ"},
		"bad month":    {Key: card.Key, Category: "Admin", Property: "SP", Period: "Dec 2025"},
		"unknown key":  {Key: "nope", Category: "Admin", Property: "SP"},
	} {
		if w := post(t, s, "POST", "/api/decisions", d); w.Code < 400 {
			t.Errorf("%s: accepted (%d)", name, w.Code)
		}
	}
	// Period override moves the row out of the quarter's queue.
	w := post(t, s, "POST", "/api/decisions", decisionReq{Key: card.Key, Category: "Capital Expenditure", Property: "SP", Period: "2025-12"})
	var dr decisionResp
	_ = json.Unmarshal(w.Body.Bytes(), &dr)
	if dr.Card.Period != "2025-12" {
		t.Errorf("period override: %+v", dr.Card)
	}
}

func TestFlags(t *testing.T) {
	s := newTestServer(t)
	card := review(t, s, "quarter=2026Q1").Cards[1]
	if w := post(t, s, "POST", "/api/flags", flagReq{Key: card.Key, Question: "Costco run for which unit?"}); w.Code != 200 {
		t.Fatalf("flag: %d %s", w.Code, w.Body.String())
	}
	fl := review(t, s, "quarter=2026Q1&filter=flagged")
	if fl.Flagged != 1 || len(fl.Cards) != 1 || fl.Cards[0].Flag != "Costco run for which unit?" {
		t.Fatalf("flagged = %+v", fl)
	}
	// Deciding clears the flag and keeps the question with the decision.
	w := post(t, s, "POST", "/api/decisions", decisionReq{Key: card.Key, Category: "Operating Supply", Property: "SP"})
	var dr decisionResp
	_ = json.Unmarshal(w.Body.Bytes(), &dr)
	if dr.Card.Flagged || dr.Card.Note != "Discussed: Costco run for which unit?" {
		t.Errorf("after decision: %+v", dr.Card)
	}
	// Explicit unflag.
	_ = post(t, s, "POST", "/api/flags", flagReq{Key: card.Key, Question: "again"})
	if w := post(t, s, http.MethodDelete, "/api/flags/"+card.Key, nil); w.Code != 200 {
		t.Errorf("unflag: %d", w.Code)
	}
	if review(t, s, "quarter=2026Q1&filter=flagged").Flagged != 0 {
		t.Error("flag not cleared")
	}
	if w := post(t, s, "POST", "/api/flags", flagReq{Key: "nope", Question: "x"}); w.Code != 404 {
		t.Errorf("flag unknown key: %d", w.Code)
	}
}

// TestReviewByKeys: keys= lists exactly those rows, even from other quarters
// (Reconcile links a Q2 card share to the Q1 charges behind it).
func TestReviewByKeys(t *testing.T) {
	s := newTestServer(t)
	q1, q2 := review(t, s, "quarter=2026Q1&filter=all"), review(t, s, "quarter=2026Q2&filter=all")
	a, b := q1.Cards[0].Key, q2.Cards[0].Key
	rv := review(t, s, "quarter=2026Q2&filter=all&keys="+a+","+b)
	if len(rv.Cards) != 2 || rv.Cards[0].Key != a || rv.Cards[1].Key != b {
		t.Fatalf("keys filter = %+v", rv.Cards)
	}
	if rv := review(t, s, "quarter=2026Q2&filter=all&keys=nope"); len(rv.Cards) != 0 {
		t.Errorf("unknown key = %d cards", len(rv.Cards))
	}
}
