// Package importer parses bank and card CSV exports into normalized
// transactions, driven entirely by format config (SPEC.md §4).
package importer

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// maxRowErrors caps how many bad rows are reported for one file.
const maxRowErrors = 20

// Result is the outcome of parsing one export file.
type Result struct {
	AccountID    string
	File         string // base name
	Transactions []core.Transaction
	Warnings     []string
}

// RowError reports a malformed row. Import of the whole file fails; rows are never skipped.
type RowError struct {
	File string
	Line int
	Msg  string
}

func (e *RowError) Error() string { return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Msg) }

// column is one logical column resolved against the file's header.
type column struct {
	header   string
	optional bool
	index    int // -1 if optional and absent
}

// Parse reads one export for the given account. name is used for error
// messages and provenance (only its base name is kept).
func Parse(cfg *config.Config, accountID, name string, r io.Reader) (*Result, error) {
	acct, ok := cfg.Account(accountID)
	if !ok {
		return nil, fmt.Errorf("unknown account %q", accountID)
	}
	f, ok := cfg.Formats[acct.Format]
	if !ok {
		return nil, fmt.Errorf("account %s: unknown format %q", accountID, acct.Format)
	}
	file := path.Base(strings.ReplaceAll(name, "\\", "/"))

	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) // UTF-8 BOM

	cr := csv.NewReader(bytes.NewReader(data))
	cr.FieldsPerRecord = -1 // tolerate trailing commas / ragged rows
	cr.LazyQuotes = true

	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: empty file (no header row)", file)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: header: %w", file, err)
	}
	cols, err := resolveColumns(f, header)
	if err != nil {
		return nil, fmt.Errorf("%s: does not look like a %s export for account %s: %w", file, acct.Format, accountID, err)
	}

	res := &Result{AccountID: accountID, File: file}
	unlisted := 0 // card members not in config card_members
	var rowErrs []error
	occurrences := map[string]int{}
	line := 1
	for {
		rec, err := cr.Read()
		line++
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			rowErrs = append(rowErrs, &RowError{file, line, err.Error()})
			break
		}
		if blank(rec) {
			continue
		}
		t, member, err := parseRow(f, cols, rec)
		if err != nil {
			if len(rowErrs) < maxRowErrors {
				rowErrs = append(rowErrs, &RowError{file, line, err.Error()})
			}
			continue
		}
		if member != "" {
			if alias, ok := cfg.CardMemberAlias(member); ok {
				t.CardMember = alias
			} else {
				unlisted++
			}
		}
		t.AccountID = accountID
		t.SourceFile = file
		t.SourceLine = line
		tuple := t.Date.Format(core.DateLayout) + "\x00" + t.Amount.BankString() + "\x00" + t.DescriptionNorm
		occurrences[tuple]++
		t.Key = core.DedupeKey(accountID, t.Date, t.Amount, t.DescriptionNorm, occurrences[tuple])
		res.Transactions = append(res.Transactions, t)
	}
	if len(rowErrs) > 0 {
		return nil, errors.Join(rowErrs...)
	}
	res.Warnings = checkBalances(file, res.Transactions)
	if unlisted > 0 {
		// The name is not repeated here: it is personal data.
		res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %d row(s) have a card member not listed under card_members in config; card_member rules skip them", file, unlisted))
	}
	return res, nil
}

func resolveColumns(f config.Format, header []string) (map[string]column, error) {
	idx := map[string]int{}
	for i, h := range header {
		key := strings.ToLower(strings.TrimSpace(h))
		if _, dup := idx[key]; !dup {
			idx[key] = i
		}
	}
	cols := map[string]column{}
	var missing []string
	for logical, h := range f.Columns {
		c := column{header: strings.TrimSuffix(h, "?"), optional: strings.HasSuffix(h, "?"), index: -1}
		if i, ok := idx[strings.ToLower(strings.TrimSpace(c.header))]; ok {
			c.index = i
		} else if !c.optional {
			missing = append(missing, fmt.Sprintf("%q", c.header))
		}
		cols[logical] = c
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("missing column(s) %s", strings.Join(missing, ", "))
	}
	return cols, nil
}

// parseRow returns the row and, when the format reads card_member, the card
// member's name (mapped to an alias by the caller, never stored).
func parseRow(f config.Format, cols map[string]column, rec []string) (core.Transaction, string, error) {
	get := func(logical string) (string, bool) {
		c, ok := cols[logical]
		if !ok || c.index < 0 {
			return "", false
		}
		if c.index >= len(rec) {
			return "", true
		}
		return strings.TrimSpace(rec[c.index]), true
	}
	var t core.Transaction

	ds, _ := get("date")
	d, err := parseDate(ds, f.DateLayouts)
	if err != nil {
		return t, "", err
	}
	t.Date = d

	as, _ := get("amount")
	amt, err := core.ParseMoney(as)
	if err != nil {
		return t, "", err
	}
	if f.Sign == "invert" {
		amt = -amt
	}
	t.Amount = amt

	desc, _ := get("description")
	if desc == "" {
		return t, "", fmt.Errorf("empty description")
	}
	c := cols["description"]
	t.DescriptionRaw = rec[c.index] // keep exactly as exported
	t.DescriptionNorm = core.NormalizeDescription(desc)

	t.BankType, _ = get("type")
	t.CheckNo, _ = get("check")
	if bs, ok := get("balance"); ok && bs != "" {
		b, err := core.ParseMoney(bs)
		if err != nil {
			return t, "", fmt.Errorf("balance: %w", err)
		}
		t.Balance = &b
	}
	member, _ := get("card_member")
	return t, member, nil
}

func parseDate(s string, layouts []string) (time.Time, error) {
	if s == "" {
		return time.Time{}, fmt.Errorf("empty date")
	}
	for _, l := range layouts {
		if d, err := time.Parse(l, s); err == nil {
			return d, nil
		}
	}
	return time.Time{}, fmt.Errorf("date %q matches none of %v", s, layouts)
}

func blank(rec []string) bool {
	for _, f := range rec {
		if strings.TrimSpace(f) != "" {
			return false
		}
	}
	return true
}

// checkBalances verifies the running Balance column where present. Exports may
// list newest-first or oldest-first; the direction with fewer gaps is assumed.
// Gaps are warnings: they usually mean rows are missing between exports.
func checkBalances(file string, ts []core.Transaction) []string {
	var withBal []core.Transaction
	for _, t := range ts {
		if t.Balance != nil {
			withBal = append(withBal, t)
		}
	}
	if len(withBal) < 2 {
		return nil
	}
	gaps := func(newestFirst bool) []string {
		var out []string
		for i := 0; i+1 < len(withBal); i++ {
			newer, older := withBal[i], withBal[i+1]
			if !newestFirst {
				newer, older = older, newer
			}
			if *older.Balance+newer.Amount != *newer.Balance {
				out = append(out, fmt.Sprintf("%s:%d: balance %s + amount %s != %s (rows missing between exports?)",
					file, newer.SourceLine, older.Balance.BankString(), newer.Amount.BankString(), newer.Balance.BankString()))
			}
		}
		return out
	}
	a, b := gaps(true), gaps(false)
	if len(b) < len(a) {
		return b
	}
	return a
}
