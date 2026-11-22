package sheet

import (
	"strings"
	"testing"
	"time"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
)

const tab = `Source: ,"Chase 0101, Ink 0202",,,,,,,,,
Period,Jul - Aug,,,,,,,,,
,,,,,,,,,,
Monthly,Date,Description,Amount,Ignore,Notes,Source, Category ,,Category,Income/Expense
,07/01/2026,Zelle payment from JANE ROE ABC,"$1,650.00",FALSE,,Chase 0101,Income,,Admin,$0.00
,7/3/2026,"LEDGERLY *Books Online",-$42.01,FALSE,,Ink 0202,Admin,,Capital Expenditure,$0.00
,,,,FALSE,,,NOT FOUND / ERROR,,Cleaning,$0.00
,,,,,,,,,,
`

func d(m, day int) time.Time { return time.Date(2026, time.Month(m), day, 0, 0, 0, 0, time.UTC) }

func TestParseTab(t *testing.T) {
	rows, err := ParseTab(strings.NewReader(tab), "SP", "SP.csv")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2 (formula-only and blank rows skipped)", len(rows))
	}
	r := rows[0]
	if r.Line != 5 || r.Amount != 165000 || r.Category != core.Income || r.Ignore || r.Source != "Chase 0101" || !r.Date.Equal(d(7, 1)) {
		t.Errorf("row 1 = %+v", r)
	}
	if rows[1].Amount != -4201 || !rows[1].Date.Equal(d(7, 3)) {
		t.Errorf("row 2 (unpadded date) = %+v", rows[1])
	}
}

func TestParseTabErrors(t *testing.T) {
	if _, err := ParseTab(strings.NewReader("a,b\n1,2\n"), "SP", "x.csv"); err == nil || !strings.Contains(err.Error(), "no header") {
		t.Errorf("err = %v", err)
	}
	bad := "Date,Description,Amount\n07/01/2026,X,oops\n"
	if _, err := ParseTab(strings.NewReader(bad), "SP", "x.csv"); err == nil || !strings.Contains(err.Error(), "x.csv:2") {
		t.Errorf("bad amount should name file:line, err = %v", err)
	}
}

func lr(key string, date time.Time, desc string, amt core.Money, cat core.Category, src string) report.LedgerRow {
	return report.LedgerRow{Key: key, Date: date, Description: desc, Amount: amt, Category: cat, Ignore: cat.Ignored(), Source: src}
}

func sr(prop string, line int, date time.Time, desc string, amt core.Money, cat core.Category, ignore bool, src string) Row {
	return Row{Property: prop, Line: line, Date: date, Description: desc, Amount: amt, Category: cat, Ignore: ignore, Source: src}
}

func kinds(res Result) map[string]int {
	out := map[string]int{}
	for _, d := range res.Diffs {
		out[d.Kind]++
	}
	return out
}

func TestCompare(t *testing.T) {
	tool := map[string][]report.LedgerRow{
		"SP": {
			lr("a", d(7, 1), "Zelle payment from JANE ROE ABC", 165000, core.Income, "Chase 0101"),
			lr("b", d(7, 3), "LEDGERLY *Books Online", -4201, core.Admin, "Ink 0202"),
			lr("c", d(7, 9), "HARDWARE DEPOT #12", -2500, core.RepairMaintenance, "Ink 0202"),
			lr("e", d(7, 20), "ONLINE TRANSFER TO CHK", -40000, core.Transfer, "Chase 0101"),
			lr("f", d(8, 1), "ONLY IN TOOL", -100, core.Admin, "Chase 0101"),
			lr("g", d(8, 5), "CITY LIGHT & POWER BILL", -41000, core.Utility, "Ink 0202"),
		},
		"WW": {
			lr("h", d(8, 8), "GREENLEAF LANDSCAPING", -15477, core.Landscaping, "Amex 00303"),
		},
	}
	sheet := []Row{
		sr("SP", 5, d(7, 1), "Zelle payment from JANE ROE ABC", 165000, core.Income, false, "Chase 0101"), // identical
		sr("SP", 6, d(7, 3), "LEDGERLY *Books Online", -4201, core.Admin, false, "Ink 0209"),              // label typo
		sr("SP", 7, d(7, 10), "HARDWARE DEPOT #12", -2500, core.OperatingSupply, false, "Ink 0202"),       // category + date
		sr("SP", 8, d(7, 20), "ONLINE TRANSFER TO CHK", -40000, core.Transfer, false, "Chase 0101"),       // ignore differs
		sr("SP", 9, d(8, 2), "SOMETHING THE TOOL NEVER SAW", -999, core.Admin, false, "Chase 0101"),
		sr("SP", 10, d(8, 5), "CITY LIGHT & POWER BILL", -41500, core.Utility, false, "Ink 0202"),     // amount differs
		sr("SP", 11, d(8, 8), "GREENLEAF LANDSCAPING", -15477, core.Landscaping, false, "Amex 00303"), // property differs
	}
	res := Compare(tool, sheet)
	want := map[string]int{
		DiffSourceName: 1, DiffCategory: 1, DiffDate: 1, DiffIgnore: 1, DiffAmount: 1, DiffProperty: 1,
		OnlyInSheet: 1, OnlyInTool: 1,
	}
	got := kinds(res)
	for k, n := range want {
		if got[k] != n {
			t.Errorf("%s: got %d, want %d (all: %v)", k, got[k], n, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("unexpected kinds: %v", got)
	}
	if res.Matched != 6 {
		t.Errorf("matched %d, want 6", res.Matched)
	}
	// Totals: SP sheet has Operating Supply where the tool has R&M.
	if res.SheetTotals["SP"][core.OperatingSupply] != -2500 || res.ToolTotals["SP"][core.RepairMaintenance] != -2500 {
		t.Errorf("totals wrong: sheet %v tool %v", res.SheetTotals["SP"], res.ToolTotals["SP"])
	}
	if _, ok := res.SheetTotals["WW"]; !ok {
		t.Error("a property with no sheet rows still gets (zero) sheet totals")
	}
	// IDs are stable and unique.
	again := Compare(tool, sheet)
	seen := map[string]bool{}
	for i, d := range res.Diffs {
		if seen[d.ID] {
			t.Errorf("duplicate id %s", d.ID)
		}
		seen[d.ID] = true
		if again.Diffs[i].ID != d.ID {
			t.Error("ids not stable across runs")
		}
	}
}

func TestCompareIdenticalTwins(t *testing.T) {
	tool := map[string][]report.LedgerRow{"SP": {
		lr("x1", d(5, 14), "CITY PARKING", -500, core.Admin, "Ink"),
		lr("x2", d(5, 14), "CITY PARKING", -500, core.Admin, "Ink"),
	}}
	sheet := []Row{
		sr("SP", 5, d(5, 14), "CITY PARKING", -500, core.Admin, false, "Ink"),
		sr("SP", 6, d(5, 14), "CITY PARKING", -500, core.Admin, false, "Ink"),
	}
	if res := Compare(tool, sheet); res.Matched != 2 || len(res.Diffs) != 0 {
		t.Errorf("twins: matched %d, diffs %+v", res.Matched, res.Diffs)
	}
}

func TestCompareDateSkewLimit(t *testing.T) {
	tool := map[string][]report.LedgerRow{"SP": {lr("a", d(7, 1), "X", -100, core.Admin, "L")}}
	sheet := []Row{sr("SP", 5, d(7, 5), "X", -100, core.Admin, false, "L")} // 4 days apart
	if k := kinds(Compare(tool, sheet)); k[OnlyInTool] != 1 || k[OnlyInSheet] != 1 {
		t.Errorf("rows 4 days apart must not match: %v", k)
	}
}

func TestSimilarityIgnoresACHBoilerplateAndNumbers(t *testing.T) {
	a := "ORIG CO NAME:FAKEBANK MORTGAGE ORIG ID:123 DESC DATE:0710 CO ENTRY DESCR:PAYMENTS SEC:WEB TRACE#:999 EED:260710"
	b := "ORIG CO NAME:SPINCYCLE LAUNDRY ORIG ID:456 DESC DATE:0711 CO ENTRY DESCR:PAYMENT SEC:CCD TRACE#:888 EED:260711"
	if s := similarity(a, b); s >= minAmountDiffSimilarity {
		t.Errorf("different ACH counterparties look alike: %.2f", s)
	}
	if s := similarity(a, strings.ReplaceAll(a, "123", "777")); s != 1 {
		t.Errorf("same ACH with different reference numbers: %.2f, want 1", s)
	}
	if s := similarity("Ink 0202", "Ink 0202"); s != 1 {
		t.Errorf("identical: %.2f", s)
	}
	if normLabel("Chase0909 ") != normLabel("Chase 0909") {
		t.Error("label spacing should not matter")
	}
}

func TestCompareSetsAsideGeneratedLines(t *testing.T) {
	tool := map[string][]report.LedgerRow{"SP": {
		lr("a", d(5, 12), "ONLINE PAYMENT TO ACE PLUMBING", -35000, core.DueToFrom, "Chase 0101"),
	}}
	tool["SP"][0].Generated = true
	res := Compare(tool, nil)
	if res.Generated != 1 || len(res.Diffs) != 0 {
		t.Errorf("generated lines must be set aside, not reported as only_in_tool: %+v", res)
	}
}
