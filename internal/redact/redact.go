// Package redact removes personal data from transaction descriptions before
// anything is sent to the optional AI step (SPEC.md §5.4). It is pure and
// has no network access.
package redact

import (
	"bufio"
	"io"
	"regexp"
	"strings"
)

var (
	// Zelle counterparty, up to the trailing reference code (or end).
	zelleRe = regexp.MustCompile(`^(ZELLE PAYMENT (?:FROM|TO) )(.+?)((?:\s+\S*\d\S*)*)$`)
	// ACH fields whose values identify people or accounts. IND NAME runs to
	// the next field label or the end; the others are single tokens.
	indNameRe = regexp.MustCompile(`IND NAME:.*?(\s+TRN:|$)`)
	achIDRe   = regexp.MustCompile(`(ORIG ID|IND ID|TRACE#|EED|DESC DATE):\s*\S*`)
	digitsRe  = regexp.MustCompile(`\d{4,}`)
	// Mixed letter+digit codes (reference numbers), at least 6 characters.
	codeRe = regexp.MustCompile(`\b[A-Z0-9]*[0-9][A-Z0-9]*[A-Z][A-Z0-9]*\b|\b[A-Z0-9]*[A-Z][A-Z0-9]*[0-9][A-Z0-9]*\b`)
	// Words that mark a Zelle counterparty as a business, whose name is useful.
	businessWords = []string{" LLC", " INC", " CORP", " CO", " COMPANY", " SERVICE", "SERVICES", " REPAIR",
		"PLUMBING", "ELECTRIC", "HVAC", "APPLIANCE", "LANDSCAP", "CONSTRUCTION", "CONTRACTOR", "CLEANING", "PROPERTY"}
)

// Description redacts a normalized (upper-case, single-spaced) description.
func Description(descNorm string) string {
	s := descNorm
	if m := zelleRe.FindStringSubmatch(s); m != nil {
		party := m[2]
		if !isBusiness(" " + party) {
			party = "<PERSON>"
		}
		s = m[1] + party + m[3]
	}
	s = indNameRe.ReplaceAllString(s, "IND NAME:<NAME>$1")
	s = achIDRe.ReplaceAllString(s, "$1:<ID>")
	// Mixed codes first, so "12345TC" becomes <REF> rather than "<NUM>TC".
	s = codeRe.ReplaceAllStringFunc(s, func(w string) string {
		if len(w) < 6 {
			return w
		}
		return "<REF>"
	})
	s = digitsRe.ReplaceAllString(s, "<NUM>")
	return strings.Join(strings.Fields(s), " ")
}

func isBusiness(party string) bool {
	for _, w := range businessWords {
		if strings.Contains(party+" ", w+" ") || (strings.TrimSpace(w) == w && strings.Contains(party, w)) {
			return true
		}
	}
	return false
}

// DenyList is the owner's private list of terms that must never leave the
// machine (names, account digits, street names).
type DenyList struct {
	entries []string
	lines   []int // file line of each entry
}

// ParseDenyList reads one entry per line; blank lines and # comments are ignored.
func ParseDenyList(r io.Reader) (*DenyList, error) {
	d := &DenyList{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		d.entries = append(d.entries, strings.ToUpper(strings.Join(strings.Fields(line), " ")))
		d.lines = append(d.lines, n)
	}
	return d, sc.Err()
}

// Len returns the number of entries.
func (d *DenyList) Len() int { return len(d.entries) }

// Hit reports whether text (case-insensitive, whitespace-collapsed) still
// contains any entry. It returns the file line of the first entry hit (as
// the pre-commit hook does), never the entry itself, so callers can't leak
// it into logs.
func (d *DenyList) Hit(text string) (int, bool) {
	t := strings.ToUpper(strings.Join(strings.Fields(text), " "))
	for i, e := range d.entries {
		if strings.Contains(t, e) {
			return d.lines[i], true
		}
	}
	return 0, false
}
