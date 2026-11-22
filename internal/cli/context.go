package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/ai"
	"github.com/ipramono/rentbook/internal/denyfiles"
	"github.com/ipramono/rentbook/internal/store"
)

// runContext writes the redacted context pack for a Claude Project.
func runContext(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("context", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	dir := fs.String("dir", "private", "private directory (deny-lists, bookkeeping-notes.md)")
	out := fs.String("out", "", "output file (default <dir>/out/rentbook-context.md)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		*out = filepath.Join(*dir, "out", "rentbook-context.md")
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
	notes, _ := os.ReadFile(filepath.Join(*dir, "bookkeeping-notes.md"))
	deny, err := denyfiles.Load(*dir)
	if err != nil {
		return err
	}
	pack := ai.BuildContext(c.cfg, txns, string(notes), time.Now(), deny.Mask)
	if hits := deny.AllHits(pack); len(hits) > 0 {
		return errors.New("not written: bookkeeping-notes.md contains deny-listed text at " + strings.Join(hits, ", ") + "; remove it and run again")
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(*out, []byte(pack), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %s (%d transactions, redacted). Upload it as knowledge in a Claude Project.\n", *out, len(txns))
	return nil
}
