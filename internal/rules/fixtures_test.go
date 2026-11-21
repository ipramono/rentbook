package rules

import (
	"bytes"
	"encoding/csv"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/importer"
)

// TestExampleRulesAgainstGolden applies examples/rules.yaml to every fixture
// row and compares with the generator's ground truth. The golden labels were
// produced independently of the rules, so this measures the rules.
func TestExampleRulesAgainstGolden(t *testing.T) {
	cfg := exampleCfg(t)
	e, err := LoadFile("../../examples/rules.yaml", cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := "../../testdata/fixtures"

	type row struct {
		tx   core.Transaction
		acct string
	}
	at := map[string]row{}
	files, _ := filepath.Glob(filepath.Join(dir, "exports", "*.csv"))
	for _, f := range files {
		acct, err := importer.DetectAccount(cfg, f)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		res, err := importer.Parse(cfg, acct, f, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		for _, tx := range res.Transactions {
			at["exports/"+tx.SourceFile+":"+strconv.Itoa(tx.SourceLine)] = row{tx, acct}
		}
	}

	gf, err := os.Open(filepath.Join(dir, "golden.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gf.Close() }()
	recs, err := csv.NewReader(gf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}

	var catOK, catN, propOK, propN, reviewOK, reviewN int
	for _, g := range recs[1:] {
		loc := g[0] + ":" + g[1]
		r, ok := at[loc]
		if !ok {
			t.Fatalf("%s not imported", loc)
		}
		wantProp, wantCat, expectReview, reason := g[4], core.Category(g[5]), g[8] == "true", g[9]
		viaDecision := g[10] == "true"
		phase, _ := strconv.Atoi(g[11])
		acct, _ := cfg.Account(r.acct)
		input := Input{AccountID: r.acct, Amount: r.tx.Amount, DescNorm: r.tx.DescriptionNorm}
		cat := e.Category(input)
		prop := e.Property(input, acct.DefaultProperty)

		if expectReview {
			reviewN++
			var ok bool
			switch reason {
			case "no_rule":
				ok = !cat.Decided() && len(cat.Conflict) == 0
			case "rule_conflict":
				ok = len(cat.Conflict) > 0
			case "property_ambiguous":
				ok = prop.Ambiguous && cat.Category == wantCat
			}
			if ok {
				reviewOK++
			} else {
				t.Errorf("%s (%s): expected review %q, got category %+v property %+v", loc, g[12], reason, cat, prop)
			}
			continue
		}

		catN++
		if cat.Category == wantCat {
			catOK++
		} else {
			t.Errorf("%s (%s): category %q (conflict %v), want %q", loc, g[12], cat.Category, cat.Conflict, wantCat)
		}
		// Property truth for decision rows comes from the owner, and for
		// card-side shared-card payments from payment matching (Phase 3).
		if viaDecision || phase > 1 {
			continue
		}
		propN++
		if prop.Property == wantProp && !prop.Ambiguous {
			propOK++
		} else {
			t.Errorf("%s (%s): property %+v, want %s", loc, g[12], prop, wantProp)
		}
	}
	t.Logf("category %d/%d, property %d/%d, expected-review cases %d/%d", catOK, catN, propOK, propN, reviewOK, reviewN)
	if catN == 0 || propN == 0 || reviewN == 0 {
		t.Error("vacuous: some measure covered no rows")
	}
}
