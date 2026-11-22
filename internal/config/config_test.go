package config

import (
	"strings"
	"testing"
)

func TestLoadExample(t *testing.T) {
	c, err := Load("../../examples/config.yaml")
	if err != nil {
		t.Fatalf("examples/config.yaml: %v", err)
	}
	if got := len(c.Accounts); got != 5 {
		t.Errorf("accounts = %d, want 5", got)
	}
	shared, ok := c.Account("shared-card")
	if !ok {
		t.Fatal("shared-card missing")
	}
	if shared.Payers["FK"] != "fk-checking" || shared.Payers["WW"] != "ww-checking" {
		t.Errorf("shared-card payers = %v", shared.Payers)
	}
	if c.Formats["amex"].Sign != "invert" {
		t.Error("amex sign should be invert")
	}
}

func TestValidateErrors(t *testing.T) {
	base := `
properties: [{code: SP, name: A}]
formats:
  f: {columns: {date: D, description: X, amount: A}, date_layouts: ["01/02/2006"], sign: as_is}
accounts:
`
	tests := []struct {
		name, accounts, wantErr string
	}{
		{"unknown format", `[{id: a, type: checking, format: nope, default_property: SP, source_label: L}]`, `unknown format "nope"`},
		{"unknown property", `[{id: a, type: checking, format: f, default_property: XX, source_label: L}]`, `unknown default_property "XX"`},
		{"bad type", `[{id: a, type: savings, format: f, default_property: SP, source_label: L}]`, `type must be checking or card`},
		{"payer not checking", `[{id: c, type: card, format: f, default_property: SP, source_label: L, payers: {SP: c}}]`, `must be a checking account`},
		{"payers on checking", `[{id: a, type: checking, format: f, default_property: SP, source_label: L, payers: {SP: a}}]`, `only valid on card`},
		{"unknown field", `[{id: a, type: checking, format: f, default_property: SP, source_label: L, colour: red}]`, `colour`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(base + "  " + tt.accounts + "\n"))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

// An unquoted " #" in YAML starts a comment, silently truncating header names
// like "Check or Slip #". Guard the example (and remind anyone copying it).
func TestHeaderWithHashSurvivesYAML(t *testing.T) {
	c, err := Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Formats["chase_checking"].Columns["check"]; got != "Check or Slip #?" {
		t.Errorf("check column = %q, want %q (quote it in YAML)", got, "Check or Slip #?")
	}
}

func TestBooksStart(t *testing.T) {
	base := "properties: [{code: SP, name: A}]\n"
	c, err := Parse([]byte("books_start: 2026-01-01\n" + base))
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := c.Start(); !ok || s.Format("2006-01-02") != "2026-01-01" {
		t.Errorf("Start = %v %v", s, ok)
	}
	if _, err := Parse([]byte("books_start: Jan 2026\n" + base)); err == nil || !strings.Contains(err.Error(), "books_start") {
		t.Errorf("bad date: %v", err)
	}
	c, _ = Parse([]byte(base))
	if _, ok := c.Start(); ok {
		t.Error("no books_start should mean no start")
	}
}
