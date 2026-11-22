package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/store"
)

func runStatus(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	quarter := fs.String("quarter", "", "quarter, e.g. 2026Q3 (default: latest with data)")
	if err := fs.Parse(args); err != nil {
		return err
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
	var q core.Quarter
	if *quarter != "" {
		if q, err = core.ParseQuarter(*quarter); err != nil {
			return err
		}
	} else {
		var ok bool
		if q, ok = report.LatestQuarter(txns); !ok {
			return errors.New("no transactions imported yet")
		}
	}
	st := report.BuildStatus(c.cfg, txns, q, categorize.ApproxPrefix)
	closed, err := c.st.ClosedQuarters(ctx)
	if err != nil {
		return err
	}
	st.ClosedAt = closed[q.String()]
	fmt.Fprint(stdout, st.Format(c.cfg))
	return nil
}
