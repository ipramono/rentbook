package core

// Category is a bookkeeping category from the owner's sheet (SPEC.md §3.1).
type Category string

// P&L categories.
const (
	Admin              Category = "Admin"
	CapitalExpenditure Category = "Capital Expenditure"
	Cleaning           Category = "Cleaning and Janitorial Services"
	Income             Category = "Income"
	Insurance          Category = "Insurance"
	Landscaping        Category = "Landscaping"
	Management         Category = "Management"
	Marketing          Category = "Marketing & Advertising"
	Meals              Category = "Meals Expense"
	MortgagePayment    Category = "Mortgage Payment"
	OperatingSupply    Category = "Operating Supply"
	PropertyTax        Category = "Property Tax"
	RepairMaintenance  Category = "Repair & Maintenance"
	Utility            Category = "Utility"
)

// Non-P&L categories: always ignored in totals, kept for reconciliation.
const (
	Payment   Category = "Payment"
	Transfer  Category = "Transfer"
	DueToFrom Category = "Due To/From Other Properties"
	// SecurityDeposit is tenant money held and later refunded: a liability,
	// not income or expense. Deposits in and refunds out both use it.
	SecurityDeposit Category = "Security Deposit"
)

// PnLCategories lists the P&L categories in the sheet's order.
var PnLCategories = []Category{
	Admin, CapitalExpenditure, Cleaning, Income, Insurance, Landscaping, Management,
	Marketing, Meals, MortgagePayment, OperatingSupply, PropertyTax, RepairMaintenance, Utility,
}

// NonPnLCategories lists the categories excluded from P&L totals.
var NonPnLCategories = []Category{Payment, Transfer, SecurityDeposit, DueToFrom}

// Pickable lists what an owner, a rule or the AI may assign: every category
// except Due To/From, which is always derived (SPEC.md §6).
func Pickable() []Category {
	out := append([]Category{}, PnLCategories...)
	return append(out, Payment, Transfer, SecurityDeposit)
}

// IsPnL reports whether c counts toward P&L totals.
func (c Category) IsPnL() bool {
	for _, p := range PnLCategories {
		if c == p {
			return true
		}
	}
	return false
}

// Valid reports whether c is a known category.
func (c Category) Valid() bool {
	if c.IsPnL() {
		return true
	}
	for _, n := range NonPnLCategories {
		if c == n {
			return true
		}
	}
	return false
}

// Ignored reports the sheet's Ignore flag: true for every non-P&L category.
func (c Category) Ignored() bool { return c.Valid() && !c.IsPnL() }
