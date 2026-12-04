package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/ipramono/rentbook/internal/ai"
)

// server fakes the Messages endpoint; no real API call is ever made in tests.
func server(t *testing.T, stopReason, text string, got *map[string]any, header *http.Header) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, got)
		*header = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"id": "msg_test", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
			"content":     []map[string]any{{"type": "text", "text": text}},
			"stop_reason": stopReason, "usage": map[string]any{"input_tokens": 10, "output_tokens": 5},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

var req = ai.Request{Description: "ZEPHYR HOLDINGS <NUM>", Direction: "out", AmountBucket: "$50-250",
	AccountType: "card", Property: "SP", Categories: ai.Categories()}

func TestSuggest(t *testing.T) {
	var body map[string]any
	var hdr http.Header
	srv := server(t, "end_turn", `{"category":"Admin","confidence":0.92,"reason":"business registration"}`, &body, &hdr)
	defer srv.Close()
	c := New("claude-opus-5-5", true, option.WithBaseURL(srv.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0))

	s, err := c.Suggest(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if s.Category != "Admin" || s.Confidence != 0.92 {
		t.Errorf("suggestion = %+v", s)
	}
	if body["model"] != "claude-opus-5-5" || body["fallbacks"] != "default" {
		t.Errorf("model/fallbacks wrong: %v %v", body["model"], body["fallbacks"])
	}
	oc, _ := body["output_config"].(map[string]any)
	format, _ := oc["format"].(map[string]any)
	if oc["effort"] != "low" || format["type"] != "json_schema" {
		t.Errorf("output_config = %v", oc)
	}
	if _, has := body["thinking"]; has {
		t.Error("thinking must be left unset (always on for this model)")
	}
	if !strings.Contains(hdr.Get("anthropic-beta"), "server-side-fallback-2026-07-01") {
		t.Errorf("anthropic-beta = %q", hdr.Get("anthropic-beta"))
	}
	msgs, _ := body["messages"].([]any)
	first, _ := msgs[0].(map[string]any)
	content, _ := first["content"].([]any)
	block, _ := content[0].(map[string]any)
	text, _ := block["text"].(string)
	if !strings.Contains(text, `"description":"ZEPHYR HOLDINGS <NUM>"`) {
		t.Errorf("request should carry the redacted description unescaped, got %q", text)
	}
}

func TestSuggestFallbacksOff(t *testing.T) {
	var body map[string]any
	var hdr http.Header
	srv := server(t, "end_turn", `{"category":"Admin","confidence":0.5,"reason":"r"}`, &body, &hdr)
	defer srv.Close()
	c := New("claude-opus-5-5", false, option.WithBaseURL(srv.URL), option.WithAPIKey("k"), option.WithMaxRetries(0))
	if _, err := c.Suggest(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if _, has := body["fallbacks"]; has || strings.Contains(hdr.Get("anthropic-beta"), "fallback") {
		t.Error("fallbacks must be absent when disabled")
	}
}

func TestSuggestRefusalAndBadJSON(t *testing.T) {
	var body map[string]any
	var hdr http.Header
	srv := server(t, "refusal", "", &body, &hdr)
	c := New("claude-opus-5-5", true, option.WithBaseURL(srv.URL), option.WithAPIKey("k"), option.WithMaxRetries(0))
	if _, err := c.Suggest(context.Background(), req); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Errorf("refusal: err = %v", err)
	}
	srv.Close()
	srv = server(t, "end_turn", "not json", &body, &hdr)
	defer srv.Close()
	c = New("claude-opus-5-5", true, option.WithBaseURL(srv.URL), option.WithAPIKey("k"), option.WithMaxRetries(0))
	if _, err := c.Suggest(context.Background(), req); err == nil || !strings.Contains(err.Error(), "unexpected answer") {
		t.Errorf("bad JSON: err = %v", err)
	}
}

func TestAsk(t *testing.T) {
	var body map[string]any
	var hdr http.Header
	srv := server(t, "end_turn", `{"reply":"Likely a refund of a tenant's deposit.","category":"Security Deposit","property":"WW","confidence":1.7}`, &body, &hdr)
	defer srv.Close()
	c := New("claude-opus-5-5", true, option.WithBaseURL(srv.URL), option.WithAPIKey("k"), option.WithMaxRetries(0))
	r := ai.AskRequest{Transaction: req, CurrentProperty: "WW", ChosenBy: "nothing yet", Properties: []string{"SP", "WW", "FK (only partly kept in these books; a property manager keeps the rest)"},
		Conversation: []ai.Turn{{Role: "owner", Text: "hi"}, {Role: "claude", Text: "hello"}}, Question: "Deposit refund?"}
	got, err := c.Ask(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if got.Category != "Security Deposit" || got.Property != "WW" || got.Confidence != 1 {
		t.Errorf("reply = %+v (confidence should clamp to 1)", got)
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("each question must be one self-contained user message, got %d messages", len(msgs))
	}
	oc, _ := body["output_config"].(map[string]any)
	if oc["effort"] != "medium" {
		t.Errorf("effort = %v", oc["effort"])
	}
	format, _ := oc["format"].(map[string]any)
	schema, _ := format["schema"].(map[string]any)
	propsSchema, _ := schema["properties"].(map[string]any)
	propEnum := propsSchema["property"].(map[string]any)["enum"].([]any)
	if len(propEnum) != 4 || propEnum[0] != "" || propEnum[3] != "FK" {
		t.Errorf("property enum = %v (empty allowed, codes only)", propEnum)
	}
}
