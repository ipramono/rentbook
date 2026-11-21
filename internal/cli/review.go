package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/store"
)

// reviewCategories are the categories the owner can pick (Due To/From is derived, never picked).
var reviewCategories = append(append([]core.Category{}, core.PnLCategories...), core.Payment, core.Transfer)

func runReview(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	quarter := fs.String("quarter", "", "quarter to review, e.g. 2026Q3 (required)")
	all := fs.Bool("all", false, "walk every row in the quarter, not only those needing review")
	if err := fs.Parse(args); err != nil {
		return err
	}
	q, err := core.ParseQuarter(*quarter)
	if err != nil {
		return err
	}
	if stdin == nil {
		return errors.New("review needs an interactive terminal")
	}
	ctx := context.Background()
	c, err := openCommon(ctx, *cfgPath, *rulesPath, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = c.st.Close() }()
	txns, err := c.st.Transactions(ctx, store.Filter{})
	if err != nil {
		return err
	}
	decisions, err := c.st.Decisions(ctx)
	if err != nil {
		return err
	}
	queue := report.Unresolved(txns, q)
	if *all {
		queue = report.InQuarter(txns, q)
	}
	if len(queue) == 0 {
		fmt.Fprintf(stdout, "nothing to review in %s\n", q)
		return nil
	}

	in := bufio.NewScanner(stdin)
	ask := func(prompt string) (string, bool) {
		fmt.Fprint(stdout, prompt)
		if !in.Scan() {
			fmt.Fprintln(stdout)
			return "", false
		}
		return strings.TrimSpace(in.Text()), true
	}
	saved, skipped := 0, 0
	defer func() {
		fmt.Fprintf(stdout, "saved %d, skipped %d, %d not reached\n", saved, skipped, len(queue)-saved-skipped)
	}()

	for i, t := range queue {
		pending := decisions[t.Key] // zero value if none
		pending.Key = t.Key
	row:
		for {
			shown := categorize.Apply(c.cfg, c.rules, t, &pending)
			printRow(stdout, i+1, len(queue), c, shown)
			choice, ok := ask("[a]ccept  [c]ategory  [p]roperty  [m]onth  [n]ote  [s]kip  [q]uit > ")
			if !ok {
				return nil
			}
			switch strings.ToLower(choice) {
			case "a":
				if shown.Category == "" {
					fmt.Fprintln(stdout, "  no category yet: pick one with c")
					continue
				}
				pending.Property, pending.Category, pending.DecidedAt = shown.Property, shown.Category, time.Now()
				if err := c.st.SaveDecision(ctx, pending); err != nil {
					return err
				}
				if err := c.st.SaveCategorizations(ctx, []core.Transaction{categorize.Apply(c.cfg, c.rules, t, &pending)}); err != nil {
					return err
				}
				saved++
				break row
			case "c":
				for n, cat := range reviewCategories {
					fmt.Fprintf(stdout, "  %2d %s\n", n+1, cat)
				}
				if v, ok := ask("  category number > "); ok {
					if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= len(reviewCategories) {
						pending.Category = reviewCategories[n-1]
					} else if v != "" {
						fmt.Fprintln(stdout, "  not a valid number")
					}
				}
			case "p":
				for n, p := range c.cfg.Properties {
					fmt.Fprintf(stdout, "  %d %s (%s)\n", n+1, p.Code, p.Name)
				}
				if v, ok := ask("  property number > "); ok {
					if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= len(c.cfg.Properties) {
						pending.Property = c.cfg.Properties[n-1].Code
					} else if v != "" {
						fmt.Fprintln(stdout, "  not a valid number")
					}
				}
			case "m":
				if v, ok := ask("  accounting month YYYY-MM (empty = posting month) > "); ok {
					switch {
					case v == "":
						pending.Period = ""
					case core.ValidPeriod(v):
						pending.Period = v
					default:
						fmt.Fprintln(stdout, "  not a valid month (want e.g. 2025-12)")
					}
				}
			case "n":
				if v, ok := ask("  note > "); ok {
					pending.Note = v
				}
			case "s":
				skipped++
				break row
			case "q":
				return nil
			default:
				fmt.Fprintln(stdout, "  unknown choice")
			}
		}
	}
	return nil
}

func printRow(w io.Writer, n, total int, c *common, t core.Transaction) {
	acct, _ := c.cfg.Account(t.AccountID)
	desc := t.DescriptionRaw
	if len(desc) > 100 {
		desc = desc[:100] + "…"
	}
	cat := string(t.Category)
	if cat == "" {
		cat = "(none)"
	}
	fmt.Fprintf(w, "\n[%d/%d] %s  %s  %s\n  %s\n", n, total, acct.SourceLabel, t.Date.Format("01/02/2006"), t.Amount.SheetString(), desc)
	fmt.Fprintf(w, "  category: %-28s (%s)\n  property: %-28s (%s)\n  month:    %s\n", cat, orNone(t.CategorySource), t.Property, t.PropertySource, t.Period)
	if t.Note != "" {
		fmt.Fprintf(w, "  note:     %s\n", t.Note)
	}
	if t.NeedsReview() {
		fmt.Fprintf(w, "  needs review: %s\n", strings.Join(t.ReviewReasons, ", "))
	}
	if t.Detail != "" {
		fmt.Fprintf(w, "  detail: %s\n", t.Detail)
	}
}

func orNone(s string) string {
	if s == "" {
		return "no rule"
	}
	return s
}
