package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipramono/rentbook/internal/ai"
)

type fakeAdvisor struct {
	calls []ai.AskRequest
	reply ai.AskReply
}

func (f *fakeAdvisor) Ask(_ context.Context, r ai.AskRequest) (ai.AskReply, error) {
	f.calls = append(f.calls, r)
	return f.reply, nil
}
func (f *fakeAdvisor) Model() string { return "fake" }

func askServer(t *testing.T) (*Server, *fakeAdvisor, string) {
	t.Helper()
	s := newTestServer(t)
	deny := filepath.Join(t.TempDir(), "priv")
	_ = os.MkdirAll(deny, 0o700)
	_ = os.WriteFile(filepath.Join(deny, "denylist.txt"), []byte("# test\nZanzibar Fakename\n"), 0o600)
	s.opt.DenyDir = deny
	f := &fakeAdvisor{reply: ai.AskReply{Reply: "Looks like a registration fee.", Category: "Admin", Property: "SP", Confidence: 0.8}}
	s.opt.Advisor = func() ai.Advisor { return f }
	key := review(t, s, "quarter=2026Q3&reason=no_rule").Cards[0].Key // ZEPHYR HOLDINGS 8841
	return s, f, key
}

func TestAskPreviewIsRedacted(t *testing.T) {
	s, f, key := askServer(t)
	w := post(t, s, "POST", "/api/ai/ask/preview", askReq{Key: key, Question: "What is this charge?"})
	var p askPreviewJSON
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	if w.Code != 200 || p.Blocked || p.AIEnabled {
		t.Fatalf("preview: %d %+v", w.Code, p)
	}
	for _, want := range []string{`"description":"ZEPHYR HOLDINGS <NUM>"`, `"owner_question":"What is this charge?"`, `"needs_review_because":["no rule matched"]`, `"SP"`} {
		if !strings.Contains(p.Payload, want) {
			t.Errorf("payload missing %s:\n%s", want, p.Payload)
		}
	}
	for _, leak := range []string{"8841", "Ink 0202", "sp-card", "Property A", "greenleaf", "rule:"} {
		if strings.Contains(p.Payload, leak) {
			t.Errorf("payload leaks %q:\n%s", leak, p.Payload)
		}
	}
	if len(f.calls) != 0 {
		t.Error("preview must never call the advisor")
	}
	if !strings.HasPrefix(p.CopyText, ai.AskInstructions) || !strings.HasSuffix(p.CopyText, p.Payload) || !strings.Contains(p.CopyText, "Suggested:") {
		t.Errorf("copy text should be instructions + payload:\n%s", p.CopyText)
	}
	// Blocked text is never offered for copying.
	w = post(t, s, "POST", "/api/ai/ask/preview", askReq{Key: key, Question: "Was this zanzibar fakename?"})
	var blocked askPreviewJSON
	_ = json.Unmarshal(w.Body.Bytes(), &blocked)
	if !blocked.Blocked || blocked.CopyText != "" {
		t.Errorf("blocked preview must not offer copy text: %+v", blocked)
	}
}

func TestAskGuards(t *testing.T) {
	s, f, key := askServer(t)
	// AI off: refused, nothing sent.
	if w := post(t, s, "POST", "/api/ai/ask", askReq{Key: key, Question: "What is this?"}); w.Code != 400 || !strings.Contains(w.Body.String(), "AI step is off") {
		t.Errorf("AI off: %d %s", w.Code, w.Body.String())
	}
	s.opt.Config.AI.Enabled = true
	defer func() { s.opt.Config.AI.Enabled = false }()

	// A deny-listed name typed by the owner is never sent.
	w := post(t, s, "POST", "/api/ai/ask", askReq{Key: key, Question: "Did ZANZIBAR  fakename pay this?"})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "denylist.txt:2") || strings.Contains(strings.ToUpper(w.Body.String()), "ZANZIBAR") {
		t.Errorf("deny-listed question: %d %s", w.Code, w.Body.String())
	}
	// Same for the earlier conversation.
	w = post(t, s, "POST", "/api/ai/ask", askReq{Key: key, Question: "And now?", History: []ai.Turn{{Role: "owner", Text: "zanzibar fakename"}}})
	if w.Code != 400 {
		t.Errorf("deny-listed history: %d", w.Code)
	}
	if len(f.calls) != 0 {
		t.Fatalf("advisor called %d times despite refusals", len(f.calls))
	}

	// Allowed question: answered; history is passed along.
	w = post(t, s, "POST", "/api/ai/ask", askReq{Key: key, Question: "What is this?", History: []ai.Turn{{Role: "owner", Text: "hi"}, {Role: "claude", Text: "hello"}}})
	var rep askReplyJSON
	_ = json.Unmarshal(w.Body.Bytes(), &rep)
	if w.Code != 200 || rep.Category != "Admin" || rep.Property != "SP" || rep.Model != "fake" || len(f.calls) != 1 || len(f.calls[0].Conversation) != 2 {
		t.Errorf("ask: %d %+v calls=%d", w.Code, rep, len(f.calls))
	}
	// Suggestions outside the allowed lists are dropped.
	f.reply = ai.AskReply{Reply: "?", Category: "Groceries", Property: "ZZ"}
	w = post(t, s, "POST", "/api/ai/ask", askReq{Key: key, Question: "Again?"})
	_ = json.Unmarshal(w.Body.Bytes(), &rep)
	if rep.Category != "" || rep.Property != "" {
		t.Errorf("invalid suggestion should be dropped: %+v", rep)
	}
	// Bad input.
	for name, rq := range map[string]askReq{
		"empty question": {Key: key, Question: "  "},
		"unknown card":   {Key: "nope", Question: "x"},
		"bad role":       {Key: key, Question: "x", History: []ai.Turn{{Role: "system", Text: "x"}}},
	} {
		if w := post(t, s, "POST", "/api/ai/ask", rq); w.Code != 400 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
}

func TestAskFailsClosedWithoutDenyList(t *testing.T) {
	s, f, key := askServer(t)
	s.opt.DenyDir = filepath.Join(t.TempDir(), "missing")
	s.opt.Config.AI.Enabled = true
	defer func() { s.opt.Config.AI.Enabled = false }()
	w := post(t, s, "POST", "/api/ai/ask/preview", askReq{Key: key, Question: "x"})
	var p askPreviewJSON
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	if !p.Blocked {
		t.Errorf("preview without a deny-list must show blocked: %+v", p)
	}
	if w := post(t, s, "POST", "/api/ai/ask", askReq{Key: key, Question: "x"}); w.Code != 400 || len(f.calls) != 0 {
		t.Errorf("ask without a deny-list: %d calls=%d", w.Code, len(f.calls))
	}
}

func TestAskIncludesSimilarAndNotes(t *testing.T) {
	s, _, _ := askServer(t)
	s.opt.NotesPath = filepath.Join(s.opt.DenyDir, "bookkeeping-notes.md")
	_ = os.WriteFile(s.opt.NotesPath, []byte("Zelle from tenants is rent (Income)."), 0o600)
	var key string
	for _, c := range review(t, s, "quarter=2026Q2&filter=all").Cards {
		if strings.HasPrefix(c.Description, "Zelle payment from") {
			key = c.Key
			break
		}
	}
	w := post(t, s, "POST", "/api/ai/ask/preview", askReq{Key: key, Question: "Is this rent?"})
	var p askPreviewJSON
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	if !strings.Contains(p.Payload, `"similar_in_your_books":[{"description":"ZELLE PAYMENT FROM <PERSON> <REF>"`) || !strings.Contains(p.Payload, `"owner_notes":"Zelle from tenants is rent (Income)."`) {
		t.Errorf("payload missing similar/notes:\n%s", p.Payload)
	}
}

func TestContextDownload(t *testing.T) {
	s, _, _ := askServer(t)
	w := do(t, s, req{path: "/api/context", token: s.Token()})
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), `attachment; filename="rentbook-context-`) || !strings.Contains(w.Body.String(), "## Transactions (redacted)") {
		t.Fatalf("download: %d %q", w.Code, w.Header().Get("Content-Disposition"))
	}
	// A deny-listed term in the notes blocks the pack and says where.
	s.opt.NotesPath = filepath.Join(s.opt.DenyDir, "bookkeeping-notes.md")
	_ = os.WriteFile(s.opt.NotesPath, []byte("Unit 2 is rented to Zanzibar Fakename."), 0o600)
	w = do(t, s, req{path: "/api/context", token: s.Token()})
	if w.Code != 409 || !strings.Contains(w.Body.String(), "denylist.txt:2") || strings.Contains(strings.ToUpper(w.Body.String()), "ZANZIBAR") {
		t.Errorf("blocked pack: %d %s", w.Code, w.Body.String())
	}
	if w := do(t, s, req{path: "/api/context"}); w.Code != 403 {
		t.Errorf("context without token: %d", w.Code)
	}
}

// Deny-listed text that comes from bank data is masked, not refused; text
// the owner types (notes) is still refused.
func TestDenyTermsInBankDataAreMasked(t *testing.T) {
	s, _, key := askServer(t)
	_ = os.WriteFile(filepath.Join(s.opt.DenyDir, "denylist.txt"), []byte("# test\nZanzibar Fakename\nZephyr Holdings\n"), 0o600)
	w := post(t, s, "POST", "/api/ai/ask/preview", askReq{Key: key, Question: "What is this?"})
	var p askPreviewJSON
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	if p.Blocked || !strings.Contains(p.Payload, `"description":"<PRIVATE> <NUM>"`) || strings.Contains(strings.ToUpper(p.Payload), "ZEPHYR") {
		t.Errorf("bank-derived deny term should be masked: %+v", p)
	}
	w = do(t, s, req{path: "/api/context", token: s.Token()})
	if w.Code != 200 || strings.Contains(strings.ToUpper(w.Body.String()), "ZEPHYR") || !strings.Contains(w.Body.String(), "<PRIVATE>") {
		t.Errorf("context pack should mask, not refuse: %d", w.Code)
	}
}
