// Package redact removes personal data from transaction descriptions before
// anything is sent to the optional AI step (SPEC.md §5.4). It is pure and
// has no network access.
package redact

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strings"
)

var (
	// Zelle counterparty, up to the trailing reference code (or end).
	zelleRe = regexp.MustCompile(`^(ZELLE PAYMENT (?:FROM|TO) )(.+?)((?:\s+\S*\d\S*)*)$`)
	// Chase bill-pay: "ONLINE PAYMENT 123 TO <payee> 10/27".
	billPayRe = regexp.MustCompile(`^(ONLINE PAYMENT \S+ TO )(.+?)(\s+\d\d/\d\d)?$`)
	// ACH fields whose values identify people or accounts. IND NAME runs to
	// the next field label or the end; IND ID runs to IND NAME (fixed-width
	// fields can hold extra words); the others are single tokens.
	indNameRe = regexp.MustCompile(`IND NAME:.*?(\s+TRN:|$)`)
	indIDRe   = regexp.MustCompile(`IND ID:.*?\s(IND NAME:)`)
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
	if m := billPayRe.FindStringSubmatch(s); m != nil {
		party := m[2]
		if !isBusiness(" " + party) {
			party = "<PERSON>"
		}
		s = m[1] + party + m[3]
	}
	s = indIDRe.ReplaceAllString(s, "IND ID:<ID> $1")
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
	lines   []int    // file line of each entry
	files   []string // file of each entry (display name)
}

// ParseDenyList reads one entry per line; blank lines and # comments are ignored.
func ParseDenyList(r io.Reader) (*DenyList, error) {
	d := &DenyList{}
	return d, d.add(r, "")
}

// Add merges entries from another file, recording name for hit messages.
func (d *DenyList) Add(r io.Reader, name string) error { return d.add(r, name) }

// Allow removes entries that appear in an allow-list (owner's exceptions).
func (d *DenyList) Allow(r io.Reader) error {
	allow, err := ParseDenyList(r)
	if err != nil {
		return err
	}
	ok := map[string]bool{}
	for _, e := range allow.entries {
		ok[e] = true
	}
	var e2 []string
	var l2 []int
	var f2 []string
	for i, e := range d.entries {
		if !ok[e] {
			e2, l2, f2 = append(e2, e), append(l2, d.lines[i]), append(f2, d.files[i])
		}
	}
	d.entries, d.lines, d.files = e2, l2, f2
	return nil
}

// Has reports whether text exactly equals an entry (after normalization).
func (d *DenyList) Has(text string) bool {
	t := strings.ToUpper(strings.Join(strings.Fields(text), " "))
	for _, e := range d.entries {
		if e == t {
			return true
		}
	}
	return false
}

func (d *DenyList) add(r io.Reader, name string) error {
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		d.entries = append(d.entries, strings.ToUpper(strings.Join(strings.Fields(line), " ")))
		d.lines = append(d.lines, n)
		d.files = append(d.files, name)
	}
	return sc.Err()
}

// Len returns the number of entries.
func (d *DenyList) Len() int { return len(d.entries) }

// Hit reports whether text (case-insensitive, whitespace-collapsed) still
// contains any entry. It returns the file line of the first entry hit (as
// the hooks do), never the entry itself, so callers can't leak it into logs.
func (d *DenyList) Hit(text string) (int, bool) {
	_, line, ok := d.HitWhere(text)
	return line, ok
}

// Mask replaces every deny-listed entry in text with <PRIVATE>
// (case-insensitive, any whitespace between words). It is used on text that
// comes from bank data; text the owner types is refused instead, so they
// notice.
func (d *DenyList) Mask(text string) string {
	for _, e := range d.entries {
		re := regexp.MustCompile(`(?i)` + strings.Join(strings.Fields(regexp.QuoteMeta(e)), `\s+`))
		text = re.ReplaceAllString(text, "<PRIVATE>")
	}
	return text
}

// AllHits lists every entry still present in text as "file:line" (never the
// entry itself), for reports that must say exactly what to fix.
func (d *DenyList) AllHits(text string) []string {
	t := strings.ToUpper(strings.Join(strings.Fields(text), " "))
	var out []string
	for i, e := range d.entries {
		if strings.Contains(t, e) {
			f := d.files[i]
			if f == "" {
				f = "deny-list"
			}
			out = append(out, fmt.Sprintf("%s:%d", f, d.lines[i]))
		}
	}
	return out
}

// HitWhere is Hit plus the file the entry came from.
func (d *DenyList) HitWhere(text string) (file string, line int, ok bool) {
	t := strings.ToUpper(strings.Join(strings.Fields(text), " "))
	for i, e := range d.entries {
		if strings.Contains(t, e) {
			return d.files[i], d.lines[i], true
		}
	}
	return "", 0, false
}
