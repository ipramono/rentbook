package core

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// DateLayout is the canonical date format used in keys and storage.
const DateLayout = "2006-01-02"

// Transaction is one row from a bank or card export after normalization
// (SPEC.md §3). Categorization fields are added in later Phase 1 steps.
type Transaction struct {
	Key             string // dedupe key, see DedupeKey
	AccountID       string
	Date            time.Time // transaction date (UTC midnight)
	Amount          Money     // money out is negative
	DescriptionRaw  string    // exactly as exported
	DescriptionNorm string    // upper-cased, whitespace collapsed
	BankType        string    // the export's Type column, if any
	CheckNo         string
	CardMember      string // alias of the card member from config card_members; never the name
	Balance         *Money // running balance, checking exports only
	SourceFile      string // base name of the file it was first imported from
	SourceLine      int    // 1-based line in that file (header is line 1)

	// Categorization (SPEC.md §5), filled by the categorize package.
	Property       string
	Category       Category // empty when unresolved
	Period         string   // accounting month "YYYY-MM"
	PropertySource string   // "default", "rule:<id>", "decision"
	CategorySource string   // "rule:<id>", "decision", or empty when unresolved
	Detail         string   // human explanation: approximate match, conflicting rules, ...
	ReviewReasons  []string // non-empty means the row needs the owner
	Note           string   // owner's review note
}

// Review reasons (SPEC.md §5).
const (
	ReasonNoRule            = "no_rule"
	ReasonRuleConflict      = "rule_conflict"
	ReasonPropertyAmbiguous = "property_ambiguous"
	ReasonAILowConfidence   = "ai_low_confidence"
)

// Flag marks a transaction to discuss with partners (SPEC.md §17.4).
// Explanation marks a reconciliation item as known and correct: the other
// side is outside the imported accounts (SPEC.md §17.4 item 4).
type Explanation struct {
	Key  string
	Note string
	At   time.Time
}

type Flag struct {
	Key       string
	Question  string
	CreatedAt time.Time
}

// Suggestion is an AI category suggestion for one transaction, kept so the
// pipeline can re-run without calling the API again (SPEC.md §5.4).
type Suggestion struct {
	Key        string
	Category   Category
	Confidence float64 // 0..1
	Reason     string
	Model      string
	CreatedAt  time.Time
}

// NeedsReview reports whether the owner must look at this row.
func (t Transaction) NeedsReview() bool { return len(t.ReviewReasons) > 0 }

// Decision is the owner's answer for one transaction. Empty fields mean
// "not decided by the owner"; rules still apply to those aspects.
type Decision struct {
	Key       string
	Property  string
	Category  Category
	Period    string // "YYYY-MM" period override
	Note      string
	DecidedAt time.Time
}

// NormalizeDescription upper-cases and collapses whitespace for matching.
func NormalizeDescription(s string) string {
	return strings.Join(strings.Fields(strings.ToUpper(s)), " ")
}

// DedupeKey identifies a transaction across overlapping exports (SPEC.md §4.4).
// n is the 1-based occurrence of the (account, date, amount, description)
// tuple within one file, so genuinely identical same-day rows stay distinct.
func DedupeKey(accountID string, date time.Time, amount Money, descNorm string, n int) string {
	h := sha256.New()
	for _, part := range []string{
		accountID, date.Format(DateLayout), strconv.FormatInt(int64(amount), 10), descNorm, strconv.Itoa(n),
	} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
