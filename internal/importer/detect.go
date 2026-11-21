package importer

import (
	"fmt"
	"path"
	"strings"

	"github.com/ipramono/rentbook/internal/config"
)

// DetectAccount finds the account whose filename_globs match the file's base
// name (case-insensitive, since banks often export ".CSV"). Exactly one
// account must match (SPEC.md §4.2).
func DetectAccount(cfg *config.Config, name string) (string, error) {
	base := strings.ToLower(path.Base(strings.ReplaceAll(name, "\\", "/")))
	var matches []string
	for _, a := range cfg.Accounts {
		for _, g := range a.FilenameGlobs {
			ok, err := path.Match(strings.ToLower(g), base)
			if err != nil {
				return "", fmt.Errorf("account %s: bad filename glob %q: %w", a.ID, g, err)
			}
			if ok {
				matches = append(matches, a.ID)
				break
			}
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", fmt.Errorf("%s: no account's filename_globs match; pass --account", path.Base(name))
	default:
		return "", fmt.Errorf("%s: matches several accounts %v; pass --account", path.Base(name), matches)
	}
}
