// Package archtest enforces SPEC.md §11: core packages know nothing about the
// CLI, HTTP, storage drivers, or the Anthropic client.
package archtest

import (
	"os/exec"
	"strings"
	"testing"
)

const module = "github.com/ipramono/rentbook"

var corePackages = []string{"core", "importer", "rules", "categorize", "reconcile", "report", "sheet", "redact"}

var forbidden = []string{
	module + "/internal/cli",
	module + "/internal/api",
	module + "/internal/store/sqlite",
	module + "/internal/ai/anthropic",
	"github.com/anthropics/",
	"net/http",
	"database/sql",
	"modernc.org/sqlite",
}

func TestCoreDependencyRule(t *testing.T) {
	out, err := exec.Command("go", "list", "-e", "-f", `{{.ImportPath}}|{{join .Deps ","}}`, module+"/internal/...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	checked := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		pkg, deps, _ := strings.Cut(line, "|")
		if !isCore(pkg) {
			continue
		}
		checked++
		for _, dep := range strings.Split(deps, ",") {
			for _, bad := range forbidden {
				if dep == bad || strings.HasPrefix(dep, bad+"/") || (strings.HasSuffix(bad, "/") && strings.HasPrefix(dep, bad)) {
					t.Errorf("%s depends on %s (forbidden for core packages)", pkg, dep)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no core packages found; the rule would pass vacuously")
	}
}

func isCore(pkg string) bool {
	for _, c := range corePackages {
		p := module + "/internal/" + c
		if pkg == p || strings.HasPrefix(pkg, p+"/") {
			return true
		}
	}
	return false
}
