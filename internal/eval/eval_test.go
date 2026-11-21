package eval

import (
	"context"
	"strings"
	"testing"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/rules"
)

func run(t *testing.T, rulesYAML string) Report {
	t.Helper()
	cfg, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var eng *rules.Engine
	if rulesYAML == "" {
		eng, err = rules.LoadFile("../../examples/rules.yaml", cfg)
	} else {
		eng, err = rules.Load([]byte(rulesYAML), cfg)
	}
	if err != nil {
		t.Fatal(err)
	}
	r, err := Run(context.Background(), cfg, eng, "../../testdata/fixtures", 2)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestExampleRulesPass(t *testing.T) {
	r := run(t, "")
	if !r.Pass() {
		t.Fatalf("example rules should pass eval:\n%s", r)
	}
	if r.Rows == 0 || r.Category.N == 0 || r.Property.N == 0 || r.ReviewRecall.N == 0 {
		t.Errorf("vacuous report: %+v", r)
	}
}

// A wrong rule must make eval fail, and count as false-confident.
func TestWrongRuleFails(t *testing.T) {
	r := run(t, `
category_rules:
  - { match: "ZELLE PAYMENT FROM", direction: in, category: Admin }
`)
	if r.Pass() || r.FalseConfident == 0 {
		t.Fatalf("eval should fail on a wrong rule:\n%s", r)
	}
	if !strings.Contains(r.String(), "FAIL") {
		t.Error("report should say FAIL")
	}
}
