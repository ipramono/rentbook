// Package fixtures generates deterministic, entirely fake bank and card exports
// for the demo partnership in examples/config.yaml, together with golden labels
// (the generator's own ground truth, never derived from rules). See SPEC.md §12.
package fixtures

import (
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/ipramono/rentbook/internal/core"
)

// Hard-case tags. Every tag must label at least one golden row, except the
// structural cases checked separately in tests (overlap, empty quarter).
const (
	CaseSplitByAmount       = "split_by_amount"
	CaseSplitUnknownAmount  = "split_unknown_amount"
	CaseSameVendorOtherAcct = "same_vendor_other_account"
	CasePeriodOverride      = "period_override"
	CaseCrossPropChecking   = "cross_property_checking"
	CaseNonDesignatedPayer  = "nondesignated_payer"
	CaseSharedCardPayment   = "shared_card_payment"
	CaseShortPayment        = "short_payment"
	CaseWholeCardOnePayer   = "whole_card_one_payer"
	CaseQuarterEndLag       = "quarter_end_lag"
	CaseIdenticalSameDay    = "identical_same_day"
	CaseNoisyACH            = "noisy_ach"
	CaseZellePerson         = "zelle_person"
	CaseUnknownVendor       = "unknown_vendor"
	CaseRulePrecedence      = "rule_precedence"
	CaseRuleConflict        = "rule_conflict"
	CaseAmountCondition     = "amount_condition"
	CaseCardReturn          = "card_return"
	CaseAmexPaddedDesc      = "amex_padded_description"
	CaseInterPropTransfer   = "inter_property_transfer"
	CaseCardPayment         = "card_payment"
	CasePaperCheck          = "paper_check"
)

// RowCases lists every tag that must appear on at least one golden row.
var RowCases = []string{
	CaseSplitByAmount, CaseSplitUnknownAmount, CaseSameVendorOtherAcct, CasePeriodOverride,
	CaseCrossPropChecking, CaseNonDesignatedPayer, CaseSharedCardPayment, CaseShortPayment,
	CaseWholeCardOnePayer, CaseQuarterEndLag, CaseIdenticalSameDay, CaseNoisyACH,
	CaseZellePerson, CaseUnknownVendor, CaseRulePrecedence, CaseRuleConflict,
	CaseAmountCondition, CaseCardReturn, CaseAmexPaddedDesc, CaseInterPropTransfer,
	CaseCardPayment, CasePaperCheck,
}

// Review reasons (SPEC.md §5).
const (
	ReviewNoRule            = "no_rule"
	ReviewRuleConflict      = "rule_conflict"
	ReviewPropertyAmbiguous = "property_ambiguous"
)

// acctSpec is how the generator emulates one bank account's export.
type acctSpec struct {
	id         string
	format     string // chase_checking | chase_card | amex
	filePrefix string
	owner      string // property that owns the account
	padDates   bool   // chase checking: 01/02/2006 vs 1/2/2006
	checkCol   bool   // chase checking: has "Check or Slip #"
	last4      string // chase card "Card" column
	opening    core.Money
}

var acctSpecs = []acctSpec{
	{id: "sp-checking", format: "chase_checking", filePrefix: "chase0101", owner: "SP", padDates: true, checkCol: true, opening: 2500000},
	{id: "sp-card", format: "chase_card", filePrefix: "chase0202", owner: "SP", last4: "0202"},
	{id: "ww-checking", format: "chase_checking", filePrefix: "chase0404", owner: "WW", padDates: true, checkCol: false, opening: 800000},
	{id: "fk-checking", format: "chase_checking", filePrefix: "chase0909", owner: "FK", padDates: false, checkCol: true, opening: 200000},
	{id: "shared-card", format: "amex", filePrefix: "amex00303", owner: "WW"},
}

func spec(id string) acctSpec {
	for _, a := range acctSpecs {
		if a.id == id {
			return a
		}
	}
	panic("fixtures: unknown account " + id)
}

// window is one quarterly export; consecutive windows overlap on purpose.
type window struct {
	name     string // 2026Q1
	from, to time.Time
}

var windows = []window{
	{"2026Q1", day(2026, 1, 1), day(2026, 4, 4)},
	{"2026Q2", day(2026, 3, 27), day(2026, 7, 3)},
	{"2026Q3", day(2026, 6, 26), day(2026, 9, 30)},
}

// txn is one fake transaction with its ground truth.
type txn struct {
	id       string
	seq      int
	account  string
	date     time.Time
	postDate time.Time // chase card only
	desc     string
	amount   core.Money // normalized: money out negative
	property string
	category core.Category
	period   string // YYYY-MM; empty means the date's month
	review   string // expected review reason; empty = none
	decision string // owner decision note; non-empty = truth needs the decisions file
	phase    int    // earliest phase expected to get this row fully right
	tag      string

	// bank-specific columns
	details, bankType, cardCategory, checkNo string
	balance                                  core.Money
	cardMember                               string
}

func (t *txn) truthPeriod() string {
	if t.period != "" {
		return t.period
	}
	return t.date.Format("2006-01")
}

type gen struct {
	rng       *rand.Rand
	txns      []*txn
	crossprop []crossEntry // expected due-to/from entries, recorded as scenarios are built
}

// crossEntry is one expected "owedBy owes owedTo" entry (SPEC.md §6.2). The
// generator records these from its own knowledge of who paid for whom; they
// are never computed by the reconcile code.
type crossEntry struct {
	date           time.Time
	kind           string // paid_for | card_share | transfer
	owedBy, owedTo string
	amount         core.Money // positive
	note           string
}

func newGen(seed uint64) *gen {
	return &gen{rng: rand.New(rand.NewPCG(seed, seed^0x5eed))}
}

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func d26(m, d int) time.Time { return day(2026, time.Month(m), d) }

func (g *gen) add(t txn) *txn {
	t.seq = len(g.txns)
	if t.phase == 0 {
		t.phase = 1
	}
	if t.property == "" {
		t.property = spec(t.account).owner
	}
	if t.postDate.IsZero() {
		t.postDate = t.date.AddDate(0, 0, 1+g.rng.IntN(2))
	}
	p := &t
	g.txns = append(g.txns, p)
	return p
}

// between returns a random amount in [lo, hi] cents.
func (g *gen) between(lo, hi int64) core.Money {
	return core.Money(lo + g.rng.Int64N(hi-lo+1))
}

const refAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ0123456789"

func (g *gen) ref(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = refAlphabet[g.rng.IntN(len(refAlphabet))]
	}
	return string(b)
}

func (g *gen) digits(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('0' + g.rng.IntN(10))
	}
	if b[0] == '0' {
		b[0] = '7'
	}
	return string(b)
}

// ach builds a long, noisy ACH description like real Chase checking exports.
func (g *gen) ach(company, entryDescr, sec string, date time.Time, indName string) string {
	return fmt.Sprintf("ORIG CO NAME:%-24s ORIG ID:%s DESC DATE:%s CO ENTRY DESCR:%-9sSEC:%s    TRACE#:%s EED:%s   IND ID:%-30s IND NAME:%s",
		company, g.digits(10), date.Format("010206"), entryDescr, sec, g.digits(15), date.Format("060102"), g.ref(10), indName)
}

// Fake people. Obviously invented; never real tenants or partners.
var (
	spTenants = []struct {
		name string
		rent core.Money
	}{{"JANE ROE", 165000}, {"JOHN DOE", 180000}, {"ALEX SAMPLE", 210000}}
	wwTenants = []struct {
		name string
		rent core.Money
	}{{"PAT EXAMPLE", 175000}, {"CASEY TESTER", 220000}}
)

const cardMember = "D EMO"

type misc struct {
	desc     string
	cat      core.Category
	cardCat  string
	lo, hi   int64
	withCode bool
}

var miscVendors = []misc{
	{"HARDWARE DEPOT #%s", core.RepairMaintenance, "Home", 1500, 32000, true},
	{"AMAZON MKTPL*%s", core.OperatingSupply, "Shopping", 1200, 15000, true},
	{"SPARKLE CLEANING CO", core.Cleaning, "Home", 9000, 24000, false},
	{"CORNER DELI", core.Meals, "Food & Drink", 900, 4500, false},
	{"RENTAL ADS ONLINE", core.Marketing, "Professional Services", 2500, 9900, false},
}

func (g *gen) miscCharge(account string, date time.Time) {
	v := miscVendors[g.rng.IntN(len(miscVendors))]
	desc := v.desc
	if v.withCode {
		desc = fmt.Sprintf(v.desc, g.ref(4))
	}
	g.add(txn{account: account, date: date, desc: desc, amount: -g.between(v.lo, v.hi),
		category: v.cat, cardCategory: v.cardCat})
}

// build creates the whole fake world: Jan–Sep 2026 plus one Dec 2025 late item.
func (g *gen) build() {
	g.sp()
	g.ww()
	g.fk()
	g.cardPayments()
}

func (g *gen) sp() {
	for m := 1; m <= 9; m++ {
		for i, t := range spTenants {
			g.add(txn{account: "sp-checking", date: d26(m, 1+i),
				desc:   fmt.Sprintf("Zelle payment from %s %s", t.name, g.ref(12)),
				amount: t.rent, category: core.Income, details: "CREDIT", bankType: "PARTNERFI_TO_CHASE", tag: CaseZellePerson})
		}
		g.add(txn{account: "sp-checking", date: d26(m, 5),
			desc:   fmt.Sprintf("Zelle payment to SAM HELPER %s", g.digits(11)),
			amount: -45000, category: core.Management, details: "DEBIT", bankType: "QUICKPAY_DEBIT", tag: CaseZellePerson})
		g.add(txn{account: "sp-checking", date: d26(m, 10),
			desc:   g.ach("FAKEBANK MORTGAGE", "PAYMENTS", "WEB", d26(m, 10), "DEMO PARTNERSHIP"),
			amount: -420000, category: core.MortgagePayment, details: "DEBIT", bankType: "ACH_DEBIT", tag: CaseNoisyACH})
		g.add(txn{account: "sp-checking", date: d26(m, 28), desc: "MONTHLY SERVICE FEE",
			amount: -1500, category: core.Admin, details: "DEBIT", bankType: "FEE_TRANSACTION"})
		if m%3 == 1 {
			g.add(txn{account: "sp-checking", date: d26(m, 20),
				desc:   g.ach("FAKE MUTUAL INS", "INS PREM", "PPD", d26(m, 20), "DEMO PARTNERSHIP"),
				amount: -120000, category: core.Insurance, details: "DEBIT", bankType: "ACH_DEBIT", tag: CaseNoisyACH})
		}

		// SP's own card.
		g.add(txn{account: "sp-card", date: d26(m, 5), desc: "CITY LIGHT & POWER",
			amount: -g.between(30000, 55000), category: core.Utility, cardCategory: "Bills & Utilities"})
		if m%2 == 0 {
			g.add(txn{account: "sp-card", date: d26(m, 12), desc: "CITY WATER UTIL 800-555-0100",
				amount: -g.between(18000, 26000), category: core.Utility, cardCategory: "Bills & Utilities"})
		}
		// Same landscaping vendor as on the shared card; here it is simply SP's.
		g.add(txn{account: "sp-card", date: d26(m, 7), desc: "GREENLEAF LANDSCAPI...",
			amount: -14000, category: core.Landscaping, cardCategory: "Home", tag: CaseSameVendorOtherAcct})
		g.add(txn{account: "sp-card", date: d26(m, 3), desc: "LEDGERLY *Books Online",
			amount: -4201, category: core.Admin, cardCategory: "Office & Shipping"})
		g.add(txn{account: "sp-card", date: d26(m, 18), desc: "AMAZON PRIME*" + g.ref(6),
			amount: -1499, category: core.Admin, cardCategory: "Shopping", tag: CaseRulePrecedence})
		for range 2 + g.rng.IntN(3) {
			g.miscCharge("sp-card", d26(m, 8+g.rng.IntN(18)))
		}
	}

	// Hard cases on SP accounts.
	g.add(txn{account: "sp-card", date: d26(1, 6), desc: "CITY LIGHT & POWER",
		amount: -41022, category: core.Utility, cardCategory: "Bills & Utilities",
		period: "2025-12", decision: "For Dec 2025", tag: CasePeriodOverride})
	g.add(txn{account: "sp-card", date: d26(3, 14), desc: "COSTCO WHSE #0412",
		amount: -8743, category: core.OperatingSupply, cardCategory: "Shopping",
		review: ReviewRuleConflict, tag: CaseRuleConflict})
	g.add(txn{account: "sp-checking", date: d26(3, 3), desc: "CHECK 1043",
		amount: -50000, category: core.CapitalExpenditure, details: "CHECK", bankType: "CHECK_PAID", checkNo: "1043",
		review: ReviewNoRule, tag: CasePaperCheck})
	g.add(txn{account: "sp-checking", date: d26(4, 25),
		desc:   fmt.Sprintf("Online Payment %s To County Treasurer 04/25", g.digits(11)),
		amount: -612000, category: core.PropertyTax, details: "DEBIT", bankType: "BILLPAY", tag: CaseAmountCondition})
	for range 2 {
		g.add(txn{account: "sp-card", date: d26(5, 14), desc: "CITY PARKING METER",
			amount: -500, category: core.Admin, cardCategory: "Travel", tag: CaseIdenticalSameDay})
	}
	g.add(txn{account: "sp-checking", date: d26(5, 12),
		desc:   fmt.Sprintf("Online Payment %s To Ace Plumbing, Inc 05/12", g.digits(11)),
		amount: -35000, property: "WW", category: core.RepairMaintenance, details: "DEBIT", bankType: "BILLPAY",
		decision: "Plumbing repair at WW", tag: CaseCrossPropChecking})
	g.crossprop = append(g.crossprop, crossEntry{d26(5, 12), "paid_for", "WW", "SP", 35000, "SP checking paid WW's plumber"})
	g.add(txn{account: "sp-card", date: d26(6, 9), desc: "HARDWARE DEPOT #0412",
		amount: 2599, category: core.RepairMaintenance, cardCategory: "Home", bankType: "Return", tag: CaseCardReturn})
	g.add(txn{account: "sp-card", date: d26(8, 21), desc: "ZEPHYR HOLDINGS 8841",
		amount: -21000, category: core.Admin, cardCategory: "Professional Services",
		review: ReviewNoRule, tag: CaseUnknownVendor})
}

func (g *gen) ww() {
	for m := 1; m <= 9; m++ {
		for i, t := range wwTenants {
			g.add(txn{account: "ww-checking", date: d26(m, 1+i),
				desc:   fmt.Sprintf("Zelle payment from %s %s", t.name, g.ref(12)),
				amount: t.rent, category: core.Income, details: "CREDIT", bankType: "PARTNERFI_TO_CHASE", tag: CaseZellePerson})
		}
		g.add(txn{account: "ww-checking", date: d26(m, 2),
			desc:   g.ach("SPINCYCLE LAUNDRY", "PAYMENT", "CCD", d26(m, 2), "DEMO PARTNERSHIP"),
			amount: g.between(500, 4000), category: core.Income, details: "CREDIT", bankType: "ACH_CREDIT", tag: CaseNoisyACH})
		g.add(txn{account: "ww-checking", date: d26(m, 10),
			desc:   g.ach("FAKEBANK MORTGAGE", "PAYMENTS", "WEB", d26(m, 10), "DEMO PARTNERSHIP"),
			amount: -310000, category: core.MortgagePayment, details: "DEBIT", bankType: "ACH_DEBIT", tag: CaseNoisyACH})
		g.add(txn{account: "ww-checking", date: d26(m, 28), desc: "MONTHLY SERVICE FEE",
			amount: -1500, category: core.Admin, details: "DEBIT", bankType: "FEE_TRANSACTION"})
		if m%3 == 0 {
			g.add(txn{account: "ww-checking", date: d26(m, 17),
				desc:   fmt.Sprintf("Zelle payment to BOB HANDY %s", g.digits(11)),
				amount: -g.between(20000, 80000), category: core.RepairMaintenance, details: "DEBIT", bankType: "QUICKPAY_DEBIT", tag: CaseZellePerson})
		}

		// WW's charges on the shared card.
		g.add(txn{account: "shared-card", date: d26(m, 8), desc: "GREENLEAF LANDSCAPING   ANYTOWN      WA",
			amount: -15000, category: core.Landscaping, tag: CaseSplitByAmount})
		if m%2 == 1 {
			g.add(txn{account: "shared-card", date: d26(m, 14), desc: "CITY WATER UTIL 800-555-0100",
				amount: -g.between(15000, 22000), category: core.Utility})
		}
		for range 2 + g.rng.IntN(3) {
			g.miscCharge("shared-card", d26(m, 9+g.rng.IntN(17)))
		}
		// FK's landscaping moves onto the shared card from July.
		if m >= 7 {
			tag := CaseSplitByAmount
			if m == 9 {
				tag = CaseQuarterEndLag // charged in Sep, paid in Oct: unpaid at quarter end
			}
			g.add(txn{account: "shared-card", date: d26(m, 8), desc: "GREENLEAF LANDSCAPING   ANYTOWN      WA",
				amount: -12000, property: "FK", category: core.Landscaping, tag: tag})
		}
	}
	g.add(txn{account: "shared-card", date: d26(3, 19), desc: "SECRETARY OF STATE  OLYMPIA            WA",
		amount: -7000, category: core.Admin, tag: CaseAmexPaddedDesc})
	g.add(txn{account: "shared-card", date: d26(5, 20), desc: "HARDWARE DEPOT #0388",
		amount: 3150, category: core.RepairMaintenance, tag: CaseCardReturn})
	// Same vendor, amount matching neither property: must go to review, never guessed.
	g.add(txn{account: "shared-card", date: d26(8, 22), desc: "GREENLEAF LANDSCAPING   ANYTOWN      WA",
		amount: -18500, category: core.Landscaping, review: ReviewPropertyAmbiguous, tag: CaseSplitUnknownAmount})
}

func (g *gen) fk() {
	// FK's main books are kept by a property manager; its own account is quiet.
	// No FK activity at all in Q2 (empty property-quarter).
	g.add(txn{account: "fk-checking", date: d26(1, 20), desc: fmt.Sprintf("DEPOSIT  ID NUMBER %s", g.digits(6)),
		amount: 31000, category: core.Income, details: "DSLIP", bankType: "DEPOSIT"})
	g.add(txn{account: "fk-checking", date: d26(2, 22),
		desc:   fmt.Sprintf("Online Payment %s To Alarm Safety, Inc 02/22", g.digits(11)),
		amount: -24800, category: core.RepairMaintenance, details: "DEBIT", bankType: "BILLPAY"})
	g.add(txn{account: "fk-checking", date: d26(3, 2), desc: "MONTHLY SERVICE FEE",
		amount: -1500, category: core.Admin, details: "DEBIT", bankType: "FEE_TRANSACTION"})
	g.add(txn{account: "fk-checking", date: d26(7, 21), desc: fmt.Sprintf("DEPOSIT  ID NUMBER %s", g.digits(6)),
		amount: 28500, category: core.Income, details: "DSLIP", bankType: "DEPOSIT"})
	g.add(txn{account: "fk-checking", date: d26(9, 12),
		desc:   fmt.Sprintf("Online Payment %s To Alarm Safety, Inc 09/12", g.digits(11)),
		amount: -18000, category: core.RepairMaintenance, details: "DEBIT", bankType: "BILLPAY"})
	g.add(txn{account: "fk-checking", date: d26(9, 25), desc: fmt.Sprintf("DEPOSIT  ID NUMBER %s", g.digits(6)),
		amount: 30000, category: core.Income, details: "DSLIP", bankType: "DEPOSIT"})

	// Inter-property transfer FK -> SP (both sides).
	txID := g.digits(11)
	g.add(txn{account: "fk-checking", date: d26(2, 9),
		desc:   fmt.Sprintf("Online Transfer to CHK ...0101 transaction#: %s 02/09", txID),
		amount: -40000, category: core.Transfer, details: "DEBIT", bankType: "ACCT_XFER", tag: CaseInterPropTransfer})
	g.add(txn{account: "sp-checking", date: d26(2, 9),
		desc:   fmt.Sprintf("Online Transfer from CHK ...0909 transaction#: %s", txID),
		amount: 40000, category: core.Transfer, details: "CREDIT", bankType: "ACCT_XFER", tag: CaseInterPropTransfer})
	g.crossprop = append(g.crossprop, crossEntry{d26(2, 9), "transfer", "SP", "FK", 40000, "FK transferred to SP"})
}

// chargesFor sums the net non-payment activity on a card in a month for one property.
func (g *gen) chargesFor(account, property string, m int) core.Money {
	var sum core.Money
	for _, t := range g.txns {
		if t.account == account && t.category != core.Payment && int(t.date.Month()) == m &&
			t.date.Year() == 2026 && (property == "" || t.property == property) {
			sum += t.amount
		}
	}
	return -sum
}

// cardPayments pays each month's card charges on the 15th/16th of the next month.
func (g *gen) cardPayments() {
	for m := 2; m <= 9; m++ {
		// SP card: paid in full by SP checking.
		if amt := g.chargesFor("sp-card", "", m-1); amt > 0 {
			g.add(txn{account: "sp-checking", date: d26(m, 15),
				desc:   fmt.Sprintf("Payment to Chase card ending in 0202 %02d/15", m),
				amount: -amt, category: core.Payment, details: "DEBIT", bankType: "LOAN_PMT", tag: CaseCardPayment})
			g.add(txn{account: "sp-card", date: d26(m, 15), postDate: d26(m, 15), desc: "Payment Thank You-Mobile",
				amount: amt, category: core.Payment, bankType: "Payment", tag: CaseCardPayment})
		}

		// Shared card: each property pays its own share, except the hard cases.
		ww := g.chargesFor("shared-card", "WW", m-1)
		fk := g.chargesFor("shared-card", "FK", m-1)
		switch m {
		case 8:
			g.amexPayment("sp-checking", m, 15, ww, CaseNonDesignatedPayer) // SP pays WW's July share
			g.amexPayment("fk-checking", m, 16, fk-2000, CaseShortPayment)  // FK pays $20 short
			g.crossprop = append(g.crossprop, crossEntry{d26(8, 16), "card_share", "WW", "SP", ww, "SP paid WW's July share of the shared card"})
		case 9:
			g.amexPayment("ww-checking", m, 15, ww+fk, CaseWholeCardOnePayer) // WW covers FK's August share too
			// WW's payment covers WW's own August share, then FK's oldest unpaid
			// charges: the $20 left from July's short payment, then $100 of August.
			g.crossprop = append(g.crossprop, crossEntry{d26(9, 16), "card_share", "FK", "WW", fk, "WW covered FK's unpaid shared-card charges"})
		default:
			g.amexPayment("ww-checking", m, 15, ww, CaseSharedCardPayment)
			g.amexPayment("fk-checking", m, 16, fk, CaseSharedCardPayment)
		}
	}
}

func (g *gen) amexPayment(from string, m, d int, amt core.Money, tag string) {
	if amt <= 0 {
		return
	}
	date := d26(m, d)
	g.add(txn{account: from, date: date,
		desc:   g.ach("AMERICAN EXPRESS", "ACH PMT", "CCD", date, "DEMO PARTNERSHIP"),
		amount: -amt, category: core.Payment, details: "DEBIT", bankType: "ACH_DEBIT", tag: tag})
	// Card side: which property it belongs to is decided by payment matching (Phase 3).
	g.add(txn{account: "shared-card", date: date.AddDate(0, 0, 1), desc: "ONLINE PAYMENT - THANK YOU",
		amount: amt, property: spec(from).owner, category: core.Payment, phase: 3, tag: tag})
}
