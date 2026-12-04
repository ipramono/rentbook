package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ipramono/rentbook/internal/denyfiles"
)

// runDenylist regenerates the automatic list and prints it by source.
func runDenylist(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("denylist", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	dir := fs.String("dir", "private", "directory holding the deny-list files")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	c, err := openCommon(ctx, *cfgPath, *rulesPath, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = c.st.Close() }()
	added, total, err := denyfiles.RefreshAuto(ctx, c.cfg, c.st, *dir)
	if err != nil {
		return err
	}
	data, _ := os.ReadFile(filepath.Join(*dir, denyfiles.Auto))
	fmt.Fprint(stdout, string(data))
	fmt.Fprintf(stdout, "\n%d automatic entries (%d new) in %s\n", total, len(added), filepath.Join(*dir, denyfiles.Auto))
	return nil
}
