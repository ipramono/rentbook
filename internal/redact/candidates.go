package redact

import (
	"regexp"
	"sort"
	"strings"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// Candidate is a deny-list entry derived automatically from the owner's data.
type Candidate struct {
	Text   string // upper-case, single-spaced
	Source string // why it was added, e.g. "zelle counterparty"
}

var (
	zelleParty = regexp.MustCompile(`^ZELLE PAYMENT (?:FROM|TO) (.+?)(?:\s+\S*\d\S*)*$`)
	indName    = regexp.MustCompile(`IND NAME:(.*?)(?:\s+TRN:|$)`)
	// References to account numbers: "CHK ...5551", "CARD ENDING IN 5552",
	// "####5553", "ACCT 1234", "XXXX1234".
	acctRef = regexp.MustCompile(`(?:\.\.\.|ENDING IN |#{2,}|X{2,}|ACCT(?:OUNT)? (?:NO\.? )?)(\d{4,})`)
	digits3 = regexp.MustCompile(`\d{3,}`)
)

// generic words that must never become entries on their own (they would block
// ordinary text); names are kept only when they are more than one of these.
var generic = map[string]bool{
	"LLC": true, "INC": true, "THE": true, "AND": true, "PROPERTY": true, "PROPERTIES": true,
	"PARTNERSHIP": true, "PAYMENT": true, "TRANSFER": true, "ONLINE": true, "DEPOSIT": true,
}

// Candidates derives deny-list entries from config and transactions:
// partnership and property names, configured account digits, account
// numbers referenced in descriptions, Zelle counterparties that are people,
// and ACH IND NAME values. Entries shorter than 4 characters are dropped.
func Candidates(cfg *config.Config, txns []core.Transaction) []Candidate {
	seen := map[string]Candidate{}
	add := func(text, source string) {
		t := strings.ToUpper(strings.Join(strings.Fields(strings.Trim(text, " .*-")), " "))
		if len(t) < 4 || generic[t] {
			return
		}
		if _, ok := seen[t]; !ok {
			seen[t] = Candidate{Text: t, Source: source}
		}
	}
	add(cfg.Entity.Name, "config: entity")
	for _, p := range cfg.Properties {
		add(p.Name, "config: property")
	}
	for _, a := range cfg.Accounts {
		for _, d := range digits3.FindAllString(a.SourceLabel, -1) {
			if len(d) >= 4 {
				add(d, "config: account "+a.ID)
			}
		}
	}
	for _, t := range txns {
		d := t.DescriptionNorm
		if m := zelleParty.FindStringSubmatch(d); m != nil && !isBusiness(" "+m[1]) {
			add(zelleName(m[1]), "zelle counterparty")
		}
		if m := indName.FindStringSubmatch(d); m != nil {
			add(achName(m[1]), "ach ind name")
		}
		for _, m := range acctRef.FindAllStringSubmatch(d, -1) {
			add(m[1], "account reference")
		}
	}
	// Drop candidates that contain a shorter candidate: the shorter one
	// already blocks everything the longer one would.
	out := make([]Candidate, 0, len(seen))
	for _, c := range seen {
		redundant := false
		for _, o := range seen {
			if o.Text != c.Text && strings.Contains(c.Text, o.Text) {
				redundant = true
				break
			}
		}
		if !redundant {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Text < out[j].Text })
	return out
}

// zelleName drops a trailing reference code: Zelle appends one (letters
// and/or digits, usually 11-12 characters) that changes on every payment, so
// keeping it would make the entry useless for the next one.
func zelleName(party string) string {
	w := strings.Fields(party)
	if len(w) >= 3 && len(w[len(w)-1]) >= 10 {
		w = w[:len(w)-1]
	}
	return strings.Join(w, " ")
}

// achName cuts an IND NAME at the first word containing a digit or "#", at
// " - ", and drops a short code glued on with "-" ("ACME LLC-A1L").
func achName(v string) string {
	v = strings.TrimRight(v, ". ")
	if i := strings.Index(v, " - "); i > 0 {
		v = v[:i]
	}
	var w []string
	for _, f := range strings.Fields(v) {
		if strings.ContainsAny(f, "0123456789#") {
			break
		}
		w = append(w, f)
	}
	v = strings.Join(w, " ")
	if i := strings.LastIndex(v, "-"); i > 0 && len(v)-i <= 5 {
		v = v[:i]
	}
	return v
}
