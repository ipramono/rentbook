package sheet

import (
	"strings"

	"github.com/ipramono/rentbook/internal/core"
)

// Adoption kinds: why a sheet row's answer would be (or isn't) adopted.
const (
	AdoptReview    = "review"      // the row is waiting for review: take the sheet's answer
	AdoptDiffers   = "differs"     // rules decided otherwise: the sheet wins (owner choice)
	AdoptSame      = "same"        // already agrees: nothing to do
	SkipDecided    = "decided"     // the owner already decided it in rentbook: keep that
	SkipCategory   = "category"    // the sheet's category can't be assigned (e.g. Due To/From)
	SkipAmount     = "amount"      // matched only by date/description: amounts differ
	SkipProperty   = "property"    // the tab isn't a known property
	SkipNoCategory = "no_category" // the sheet row has no category
)

// Adoption is one planned (or skipped) decision taken from the sheet.
type Adoption struct {
	Kind     string
	Key      string
	Sheet    Row
	Category core.Category // from the sheet
	Property string        // the sheet tab
	Note     string        // the sheet's Notes
	Before   string        // what rentbook had: "Category · Property"
}

// Adoptions plans owner decisions from a hand-made quarter (owner decision
// 2026-11-23: the sheet wins over rules, after a preview). Rows the owner
// already decided in rentbook keep that decision.
func Adoptions(res Result, txns map[string]core.Transaction, properties map[string]bool) []Adoption {
	pick := map[core.Category]bool{}
	for _, c := range core.Pickable() {
		pick[c] = true
	}
	var out []Adoption
	for _, p := range res.Pairs {
		t, ok := txns[p.Tool.Key]
		if !ok {
			continue
		}
		a := Adoption{Key: t.Key, Sheet: p.Sheet, Category: p.Sheet.Category, Property: p.Sheet.Property,
			Note: strings.TrimSpace(p.Sheet.Notes), Before: string(t.Category) + " · " + t.Property}
		switch {
		case p.AmountDiffers:
			a.Kind = SkipAmount
		case p.Sheet.Category == "":
			a.Kind = SkipNoCategory
		case !pick[p.Sheet.Category]:
			a.Kind = SkipCategory
		case !properties[p.Sheet.Property]:
			a.Kind = SkipProperty
		case t.CategorySource == "decision" || t.PropertySource == "decision":
			if t.Category == a.Category && t.Property == a.Property {
				a.Kind = AdoptSame
			} else {
				a.Kind = SkipDecided
			}
		case t.NeedsReview():
			a.Kind = AdoptReview
		case t.Category == a.Category && t.Property == a.Property:
			a.Kind = AdoptSame
		default:
			a.Kind = AdoptDiffers
		}
		out = append(out, a)
	}
	return out
}
