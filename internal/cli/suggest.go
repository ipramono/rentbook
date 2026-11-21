package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/ipramono/rentbook/internal/ai"
	"github.com/ipramono/rentbook/internal/ai/anthropic"
	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/redact"
)

const defaultDenylist = "private/denylist.txt"

// newSuggester is swapped in tests so they never call the real API.
var newSuggester = func(model string, fallbacks bool) ai.Suggester { return anthropic.New(model, fallbacks) }

func runSuggest(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("suggest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	quarter := fs.String("quarter", "", "only rows in this quarter, e.g. 2026Q3 (default: all)")
	maxRows := fs.Int("max", 0, "maximum rows to send this run (default: ai.max_rows, 50)")
	dryRun := fs.Bool("dry-run", false, "print the exact redacted requests; send nothing")
	denyPath := fs.String("denylist", defaultDenylist, "private deny-list (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	c, err := openCommon(ctx, *cfgPath, *rulesPath, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = c.st.Close() }()
	if !c.cfg.AI.Enabled && !*dryRun {
		return errors.New("the AI step is off: set `ai: { enabled: true }` in the config to use it (try --dry-run first)")
	}
	f, err := os.Open(*denyPath)
	if err != nil {
		return fmt.Errorf("refusing to run without a deny-list (%w); create %s from examples/denylist.txt", err, *denyPath)
	}
	deny, err := redact.ParseDenyList(f)
	_ = f.Close()
	if err != nil {
		return err
	}
	if deny.Len() == 0 {
		fmt.Fprintf(stderr, "warning: %s has no entries; only pattern redaction protects names\n", *denyPath)
	}
	opt := ai.Options{MaxRows: c.cfg.AI.MaxRowsOrDefault(), DryRun: *dryRun}
	if *maxRows > 0 {
		opt.MaxRows = *maxRows
	}
	if *quarter != "" {
		q, err := core.ParseQuarter(*quarter)
		if err != nil {
			return err
		}
		opt.Quarter = &q
	}
	var s ai.Suggester
	if !*dryRun {
		s = newSuggester(c.cfg.AI.ModelOrDefault(), c.cfg.AI.FallbacksEnabled())
	}
	res, err := ai.Run(ctx, c.cfg, c.st, s, deny, opt)
	if err != nil {
		return err
	}
	if *dryRun {
		fmt.Fprintf(stdout, "dry run: %d eligible row(s); %d request(s) would be sent, %d blocked by the deny-list\n", res.Eligible, res.Sent, res.Blocked)
		for _, p := range res.Previews {
			fmt.Fprintln(stdout, "  ", p)
		}
	} else {
		fmt.Fprintf(stdout, "%d eligible, %d sent to %s, %d saved, %d blocked by the deny-list, %d invalid answers\n",
			res.Eligible, res.Sent, c.cfg.AI.ModelOrDefault(), res.Saved, res.Blocked, res.Invalid)
	}
	for _, e := range res.Errors {
		fmt.Fprintln(stdout, "  note:", e)
	}
	if *dryRun {
		return nil
	}
	sum, err := categorize.Run(ctx, c.cfg, c.rules, c.st)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s; %d applied by AI (confidence >= %.2f)\n", sum, sum.AIApplied, c.cfg.AI.ThresholdOrDefault())
	return nil
}
