package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/ipramono/rentbook/internal/ai"
	"github.com/ipramono/rentbook/internal/ai/anthropic"
	"github.com/ipramono/rentbook/internal/api"
	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store/sqlite"
	"github.com/ipramono/rentbook/internal/webui"
)

func runServe(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	port := fs.Int("port", 8787, "port on 127.0.0.1 (0 = any free port)")
	noOpen := fs.Bool("no-open", false, "don't open the browser")
	denyDir := fs.String("denylist-dir", "private", "directory with the deny-list files")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	// Unlike the CLI, the UI may be the first thing run: Import is a screen, so
	// an empty database is created rather than demanded.
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	eng, err := rules.LoadFile(*rulesPath, cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*dbPath), 0o700); err != nil {
		return err
	}
	st, err := sqlite.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	c := &common{cfg: cfg, rules: eng, st: st}
	srv, err := api.New(api.Options{
		Config: c.cfg, Rules: c.rules, RulesPath: *rulesPath, Store: c.st,
		DenyDir: *denyDir, ImportDir: filepath.Join(filepath.Dir(*dbPath), "imports"), UI: webui.FS(),
		Advisor:   func() ai.Advisor { return anthropic.New(cfg.AI.ModelOrDefault(), cfg.AI.FallbacksEnabled()) },
		NotesPath: filepath.Join(*denyDir, "bookkeeping-notes.md"),
	})
	if err != nil {
		return err
	}
	l, err := api.Listen(*port)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("http://localhost:%d/", l.Addr().(*net.TCPAddr).Port)
	fmt.Fprintf(stdout, "rentbook is running at %s (this computer only). Press Ctrl-C to stop.\n", url)
	if !*noOpen {
		openBrowser(url)
	}
	return srv.Serve(l)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	default:
		return
	}
	_ = cmd.Start()
}
