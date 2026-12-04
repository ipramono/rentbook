package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/store"
)

// runTrim removes stored rows dated before the configured books start.
// Without --yes it only reports what it would remove.
func runTrim(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("trim", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	yes := fs.Bool("yes", false, "actually remove the rows (back up the database first)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	c, err := openCommon(ctx, *cfgPath, *rulesPath, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = c.st.Close() }()
	start, ok := c.cfg.Start()
	if !ok {
		return errors.New("no books_start in the config; add e.g. `books_start: 2026-01-01` first")
	}
	txns, err := c.st.Transactions(ctx, store.Filter{})
	if err != nil {
		return err
	}
	decisions, _ := c.st.Decisions(ctx)
	byAcct := map[string]int{}
	n, withDecision := 0, 0
	for _, t := range txns {
		if t.Date.Before(start) {
			n++
			byAcct[t.AccountID]++
			if _, ok := decisions[t.Key]; ok {
				withDecision++
			}
		}
	}
	fmt.Fprintf(stdout, "%d of %d stored transactions are dated before the books start (%s)", n, len(txns), start.Format("01/02/2006"))
	if withDecision > 0 {
		fmt.Fprintf(stdout, "; %d of them have your decisions", withDecision)
	}
	fmt.Fprintln(stdout)
	for _, a := range c.cfg.Accounts {
		if byAcct[a.ID] > 0 {
			fmt.Fprintf(stdout, "  %-12s %-12s %d\n", a.ID, a.SourceLabel, byAcct[a.ID])
		}
	}
	if n == 0 {
		return nil
	}
	if !*yes {
		fmt.Fprintln(stdout, "nothing removed; back up the database, then run again with --yes")
		return nil
	}
	removed, err := c.st.DeleteBefore(ctx, start)
	if err != nil {
		return err
	}
	sum, err := categorize.Run(ctx, c.cfg, c.rules, c.st)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "removed %d transactions (with their decisions, AI suggestions and flags); %s\n", removed, sum)
	return nil
}
