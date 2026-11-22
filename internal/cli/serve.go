package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/ipramono/rentbook/internal/api"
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
	c, err := openCommon(ctx, *cfgPath, *rulesPath, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = c.st.Close() }()
	srv, err := api.New(api.Options{
		Config: c.cfg, Rules: c.rules, RulesPath: *rulesPath, Store: c.st,
		DenyDir: *denyDir, ImportDir: filepath.Join(filepath.Dir(*dbPath), "imports"), UI: webui.FS(),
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
