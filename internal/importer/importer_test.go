package importer

import (
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

func cfg(t *testing.T) *config.Config {
	t.Helper()
	c, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func parse(t *testing.T, account, content string) (*Result, error) {
	t.Helper()
	return Parse(cfg(t), account, "test.csv", strings.NewReader(content))
}

func mustParse(t *testing.T, account, content string) *Result {
	t.Helper()
	r, err := parse(t, account, content)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

const chaseCheckingHeader = "Details,Posting Date,Description,Amount,Type,Balance,Check or Slip #\n"

func TestChaseChecking(t *testing.T) {
	r := mustParse(t, "sp-checking", chaseCheckingHeader+
		"DEBIT,09/15/2026,Payment to Chase card ending in 0202 09/15,-893.52,LOAN_PMT,10224.86,\n"+
		`CREDIT,9/9/2026,"Online Payment 123 To Alarm Safety, Inc 09/09",1888.5,ACH_CREDIT,11118.38,`+"\n"+
		"CHECK,9/3/2026,CHECK 1043,-500,CHECK_PAID,9229.88,1043\n")
	if len(r.Transactions) != 3 {
		t.Fatalf("got %d transactions", len(r.Transactions))
	}
	a, b, c := r.Transactions[0], r.Transactions[1], r.Transactions[2]
	if a.Amount != -89352 || a.Date.Format(core.DateLayout) != "2026-09-15" || a.BankType != "LOAN_PMT" {
		t.Errorf("row 1 = %+v", a)
	}
	if a.Balance == nil || *a.Balance != 1022486 {
		t.Errorf("row 1 balance = %v", a.Balance)
	}
	if b.DescriptionRaw != "Online Payment 123 To Alarm Safety, Inc 09/09" || b.Amount != 188850 {
		t.Errorf("row 2 (quoted comma, unpadded date) = %+v", b)
	}
	if c.CheckNo != "1043" || c.SourceLine != 4 || c.SourceFile != "test.csv" {
		t.Errorf("row 3 = %+v", c)
	}
}

func TestOptionalColumnAbsent(t *testing.T) {
	r := mustParse(t, "ww-checking", "Details,Posting Date,Description,Amount,Type,Balance\n"+
		"DEBIT,09/28/2026,MONTHLY SERVICE FEE,-15,FEE_TRANSACTION,100,\n")
	if len(r.Transactions) != 1 || r.Transactions[0].CheckNo != "" {
		t.Fatalf("got %+v", r.Transactions)
	}
}

func TestAmexSignInvertedAndCardMemberNotKept(t *testing.T) {
	r := mustParse(t, "shared-card", "Date,Receipt,Description,Card Member,Account #,Amount\n"+
		"09/16/2026,,ONLINE PAYMENT - THANK YOU,SOME PERSON,-99999,-1053.81\n"+
		"09/14/2026,,CITY WATER UTIL,SOME PERSON,-99999,160.6\n")
	if r.Transactions[0].Amount != 105381 {
		t.Errorf("payment should be money in (+), got %d", r.Transactions[0].Amount)
	}
	if r.Transactions[1].Amount != -16060 {
		t.Errorf("charge should be money out (-), got %d", r.Transactions[1].Amount)
	}
	for _, tx := range r.Transactions {
		if s := tx.DescriptionRaw + tx.DescriptionNorm + tx.BankType + tx.CheckNo; strings.Contains(s, "SOME PERSON") || strings.Contains(s, "99999") {
			t.Errorf("card member leaked into %+v", tx)
		}
	}
}

// The card member is kept only as its alias; an unlisted name keeps no alias
// and is counted in a warning that doesn't repeat it.
func TestCardMemberAlias(t *testing.T) {
	r := mustParse(t, "shared-card", "Date,Receipt,Description,Card Member,Account #,Amount\n"+
		"09/14/2026,,CITY WATER UTIL,d  emo,-99999,160.6\n"+
		"09/15/2026,,CITY WATER UTIL,SOME PERSON,-99999,12.5\n")
	if got := r.Transactions[0].CardMember; got != "demo" {
		t.Errorf("listed member alias = %q, want demo (matched ignoring case and spacing)", got)
	}
	if got := r.Transactions[1].CardMember; got != "" {
		t.Errorf("unlisted member alias = %q, want empty", got)
	}
	w := strings.Join(r.Warnings, "\n")
	if !strings.Contains(w, "1 row(s) have a card member not listed") || strings.Contains(w, "SOME PERSON") {
		t.Errorf("warnings = %q", w)
	}
}

func TestChaseCardUsesTransactionDate(t *testing.T) {
	r := mustParse(t, "sp-card", "Card,Transaction Date,Post Date,Description,Category,Type,Amount,Memo\n"+
		"0202,01/03/2026,01/04/2026,LEDGERLY *Books Online,Office & Shipping,Sale,-42.01,\n")
	if got := r.Transactions[0].Date.Format(core.DateLayout); got != "2026-01-03" {
		t.Errorf("date = %s, want transaction date 2026-01-03", got)
	}
}

func TestBOMTrailingCommasBlankLinesHeaderSpacing(t *testing.T) {
	r := mustParse(t, "sp-card", "\xef\xbb\xbf Card , transaction date,Post Date,DESCRIPTION,Category,Type,Amount,Memo,\n"+
		"0202,01/03/2026,01/04/2026,A,Shopping,Sale,-1,,\n"+
		"\n"+
		",,,,,,,,\n"+
		"0202,01/05/2026,01/06/2026,B,Shopping,Sale,-2,,\n")
	if len(r.Transactions) != 2 {
		t.Fatalf("got %d transactions, want 2", len(r.Transactions))
	}
}

func TestHeaderOnlyIsEmptyNotError(t *testing.T) {
	r := mustParse(t, "fk-checking", chaseCheckingHeader)
	if len(r.Transactions) != 0 {
		t.Errorf("got %d", len(r.Transactions))
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name, account, content, want string
	}{
		{"empty file", "sp-checking", "", "empty file"},
		{"wrong format for account", "sp-checking", "Date,Description,Card Member,Amount\n", `missing column(s) "Posting Date"`},
		{"missing required column", "sp-checking", "Details,Posting Date,Description,Type\n", `"Amount"`},
		{"bad amount", "sp-checking", chaseCheckingHeader + "DEBIT,09/15/2026,X,12.345,T,1,\n", "test.csv:2: invalid amount"},
		{"bad date", "sp-checking", chaseCheckingHeader + "DEBIT,2026-09-15,X,-1,T,1,\n", "test.csv:2: date"},
		{"empty description", "sp-checking", chaseCheckingHeader + "DEBIT,09/15/2026,,-1,T,1,\n", "empty description"},
		{"bad balance", "sp-checking", chaseCheckingHeader + "DEBIT,09/15/2026,X,-1,T,abc,\n", "balance"},
		{"unknown account", "nope", chaseCheckingHeader, "unknown account"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parse(t, tt.account, tt.content)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestAllBadRowsReportedAndFileRejected(t *testing.T) {
	_, err := parse(t, "sp-checking", chaseCheckingHeader+
		"DEBIT,09/15/2026,OK,-1,T,1,\n"+
		"DEBIT,09/15/2026,X,oops,T,1,\n"+
		"DEBIT,13/45/2026,Y,-1,T,1,\n")
	var re *RowError
	if !errors.As(err, &re) {
		t.Fatalf("want RowError, got %v", err)
	}
	if !strings.Contains(err.Error(), "test.csv:3") || !strings.Contains(err.Error(), "test.csv:4") {
		t.Errorf("both bad lines should be reported: %v", err)
	}
}

func TestIdenticalRowsKeptAndReimportStable(t *testing.T) {
	content := "Card,Transaction Date,Post Date,Description,Category,Type,Amount,Memo\n" +
		"0202,05/14/2026,05/15/2026,CITY PARKING METER,Travel,Sale,-5,\n" +
		"0202,05/14/2026,05/15/2026,CITY PARKING METER,Travel,Sale,-5,\n"
	a := mustParse(t, "sp-card", content)
	if len(a.Transactions) != 2 || a.Transactions[0].Key == a.Transactions[1].Key {
		t.Fatal("two identical same-day charges must get distinct keys")
	}
	b := mustParse(t, "sp-card", content)
	for i := range a.Transactions {
		if a.Transactions[i].Key != b.Transactions[i].Key {
			t.Error("re-parsing the same file changed keys")
		}
	}
	// Whitespace/case differences in the description don't change the key.
	c := mustParse(t, "sp-card", strings.ReplaceAll(content, "CITY PARKING METER", "City  Parking Meter"))
	if c.Transactions[0].Key != a.Transactions[0].Key {
		t.Error("normalized description should drive the key")
	}
}

func TestBalanceGapWarning(t *testing.T) {
	r := mustParse(t, "sp-checking", chaseCheckingHeader+
		"DEBIT,09/15/2026,A,-10,T,90,\n"+
		"DEBIT,09/14/2026,B,-10,T,100,\n"+ // consistent: 100 - 10 = 90
		"DEBIT,09/10/2026,C,-10,T,150,\n") // gap: 150 - 10 != 100
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "test.csv:3") {
		t.Errorf("warnings = %v", r.Warnings)
	}
	ok := mustParse(t, "sp-checking", chaseCheckingHeader+ // oldest-first order also accepted
		"DEBIT,09/10/2026,C,-10,T,100,\n"+
		"DEBIT,09/14/2026,B,-10,T,90,\n")
	if len(ok.Warnings) != 0 {
		t.Errorf("oldest-first: warnings = %v", ok.Warnings)
	}
}

func TestDetectAccount(t *testing.T) {
	c := cfg(t)
	if id, err := DetectAccount(c, "/x/private/imports/CHASE0101_2026Q3.CSV"); err != nil || id != "sp-checking" {
		t.Errorf("got %q, %v", id, err)
	}
	if _, err := DetectAccount(c, "statement.csv"); err == nil || !strings.Contains(err.Error(), "--account") {
		t.Errorf("no match: err = %v", err)
	}
	c.Accounts[1].FilenameGlobs = append(c.Accounts[1].FilenameGlobs, "chase0101_*.csv")
	if _, err := DetectAccount(c, "chase0101_x.csv"); err == nil || !strings.Contains(err.Error(), "several") {
		t.Errorf("ambiguous: err = %v", err)
	}
}

// TestFixtures imports every generated export and checks dedupe against the
// generator's ground truth: one key per txn_id, across overlapping files.
func TestFixtures(t *testing.T) {
	c := cfg(t)
	dir := "../../testdata/fixtures"
	files, _ := filepath.Glob(filepath.Join(dir, "exports", "*.csv"))
	if len(files) == 0 {
		t.Fatal("no fixture exports; run make fixtures")
	}
	keyAt := map[string]string{} // file:line -> key
	for _, f := range files {
		acct, err := DetectAccount(c, f)
		if err != nil {
			t.Fatal(err)
		}
		fh, err := os.Open(f)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Parse(c, acct, f, fh)
		_ = fh.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Warnings) > 0 {
			t.Errorf("%s: unexpected warnings %v", f, r.Warnings)
		}
		for _, tx := range r.Transactions {
			keyAt["exports/"+tx.SourceFile+":"+strconv.Itoa(tx.SourceLine)] = tx.Key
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
	keyOfTxn := map[string]string{}
	txnOfKey := map[string]string{}
	for _, g := range recs[1:] {
		at, txnID := g[0]+":"+g[1], g[2]
		key, ok := keyAt[at]
		if !ok {
			t.Errorf("golden row %s was not imported", at)
			continue
		}
		if prev, ok := keyOfTxn[txnID]; ok && prev != key {
			t.Errorf("%s: same transaction %s got two keys (overlap not deduped)", at, txnID)
		}
		keyOfTxn[txnID] = key
		if prev, ok := txnOfKey[key]; ok && prev != txnID {
			t.Errorf("%s: transactions %s and %s collapsed into one key", at, prev, txnID)
		}
		txnOfKey[key] = txnID
	}
	if len(keyAt) != len(recs)-1 {
		t.Errorf("imported %d rows, golden has %d", len(keyAt), len(recs)-1)
	}
}
