// Package config loads rentbook's YAML configuration (entity, properties,
// accounts, import formats). Phase 0 validates only what the fixture generator
// needs; full validation arrives in Phase 1.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the top-level configuration file.
type Config struct {
	Entity     Entity            `yaml:"entity"`
	BooksStart string            `yaml:"books_start,omitempty"` // YYYY-MM-DD; earlier rows are not kept
	Properties []Property        `yaml:"properties"`
	Accounts   []Account         `yaml:"accounts"`
	Formats    map[string]Format `yaml:"formats"`
	// CardMembers maps a card export's Card Member name to a short alias.
	// Only the alias is stored; rules match it with card_member (SPEC.md §3).
	CardMembers map[string]string `yaml:"card_members,omitempty"`
	AI          AI                `yaml:"ai"`
}

// CardMemberAlias returns the alias for a card member name, matched without
// regard to case or spacing, and whether the name is listed.
func (c *Config) CardMemberAlias(name string) (string, bool) {
	norm := func(s string) string { return strings.ToUpper(strings.Join(strings.Fields(s), " ")) }
	n := norm(name)
	for k, v := range c.CardMembers {
		if norm(k) == n {
			return v, true
		}
	}
	return "", false
}

// IsCardMemberAlias reports whether alias is one of the configured aliases.
func (c *Config) IsCardMemberAlias(alias string) bool {
	for _, v := range c.CardMembers {
		if v == alias {
			return true
		}
	}
	return false
}

// Entity is the partnership.
type Entity struct {
	Code string `yaml:"code"`
	Name string `yaml:"name"`
}

// Property is one rental property.
type Property struct {
	Code       string `yaml:"code"`
	Name       string `yaml:"name"`
	Scope      string `yaml:"scope,omitempty"`       // "" (full) or "partial"
	ScopeLabel string `yaml:"scope_label,omitempty"` // shown next to partial totals
}

// Account is a bank or card account whose CSV exports are imported.
type Account struct {
	ID              string            `yaml:"id"`
	Type            string            `yaml:"type"` // checking | card
	Format          string            `yaml:"format"`
	DefaultProperty string            `yaml:"default_property"`
	SourceLabel     string            `yaml:"source_label"`
	FilenameGlobs   []string          `yaml:"filename_globs"`
	Payers          map[string]string `yaml:"payers,omitempty"` // card only: property -> checking account id
}

// Format maps an export's header names to logical columns.
type Format struct {
	Columns     map[string]string `yaml:"columns"` // logical -> header name; "Name?" marks optional
	Drop        []string          `yaml:"drop,omitempty"`
	DateLayouts []string          `yaml:"date_layouts"`
	Sign        string            `yaml:"sign"` // as_is | invert
}

// AI configures the optional suggestion step (Phase 2).
type AI struct {
	Enabled   bool    `yaml:"enabled"`
	Model     string  `yaml:"model,omitempty"`     // default claude-opus-5-5
	Threshold float64 `yaml:"threshold,omitempty"` // default 0.9
	MaxRows   int     `yaml:"max_rows,omitempty"`  // per run, default 50
	Fallbacks *bool   `yaml:"fallbacks,omitempty"` // server-side refusal fallback, default on
}

// AI defaults.
const (
	DefaultAIModel     = "claude-opus-5-5"
	DefaultAIThreshold = 0.9
	DefaultAIMaxRows   = 50
)

// ModelOrDefault returns the configured model or the default.
func (a AI) ModelOrDefault() string {
	if a.Model == "" {
		return DefaultAIModel
	}
	return a.Model
}

// ThresholdOrDefault returns the configured threshold or the default.
func (a AI) ThresholdOrDefault() float64 {
	if a.Threshold == 0 {
		return DefaultAIThreshold
	}
	return a.Threshold
}

// MaxRowsOrDefault returns the configured row cap or the default.
func (a AI) MaxRowsOrDefault() int {
	if a.MaxRows <= 0 {
		return DefaultAIMaxRows
	}
	return a.MaxRows
}

// FallbacksEnabled reports whether server-side refusal fallback is on (default yes).
func (a AI) FallbacksEnabled() bool { return a.Fallbacks == nil || *a.Fallbacks }

// Load reads and validates a config file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse decodes and validates config YAML. Unknown fields are errors.
func Parse(data []byte) (*Config, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate checks internal consistency.
func (c *Config) Validate() error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf("config: "+format, args...)) }

	props := map[string]bool{}
	for _, p := range c.Properties {
		if p.Code == "" {
			add("property with empty code")
		}
		if props[p.Code] {
			add("duplicate property %q", p.Code)
		}
		props[p.Code] = true
		if p.Scope != "" && p.Scope != "partial" {
			add("property %s: scope must be empty or \"partial\", got %q", p.Code, p.Scope)
		}
	}
	if len(c.Properties) == 0 {
		add("no properties")
	}

	for name, f := range c.Formats {
		for _, col := range []string{"date", "description", "amount"} {
			if f.Columns[col] == "" {
				add("format %s: missing required column mapping %q", name, col)
			}
		}
		if len(f.DateLayouts) == 0 {
			add("format %s: no date_layouts", name)
		}
		if f.Sign != "as_is" && f.Sign != "invert" {
			add("format %s: sign must be as_is or invert, got %q", name, f.Sign)
		}
		if h := strings.TrimSuffix(f.Columns["card_member"], "?"); h != "" {
			for _, d := range f.Drop {
				if strings.EqualFold(strings.TrimSpace(d), strings.TrimSpace(h)) {
					add("format %s: %q is both read (card_member) and dropped", name, h)
				}
			}
		}
	}
	for k, v := range c.CardMembers {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" || strings.ContainsAny(v, " \t") {
			add("card_members: each entry needs a name and a one-word alias")
		}
	}

	if c.BooksStart != "" {
		if _, err := time.Parse("2006-01-02", c.BooksStart); err != nil {
			add("books_start must look like 2026-01-01, got %q", c.BooksStart)
		}
	}
	if c.AI.Threshold < 0 || c.AI.Threshold > 1 {
		add("ai.threshold must be between 0 and 1, got %v", c.AI.Threshold)
	}

	accts := map[string]Account{}
	for _, a := range c.Accounts {
		if a.ID == "" {
			add("account with empty id")
			continue
		}
		if _, dup := accts[a.ID]; dup {
			add("duplicate account %q", a.ID)
		}
		accts[a.ID] = a
		if a.Type != "checking" && a.Type != "card" {
			add("account %s: type must be checking or card, got %q", a.ID, a.Type)
		}
		if _, ok := c.Formats[a.Format]; !ok {
			add("account %s: unknown format %q", a.ID, a.Format)
		}
		if !props[a.DefaultProperty] {
			add("account %s: unknown default_property %q", a.ID, a.DefaultProperty)
		}
		if a.SourceLabel == "" {
			add("account %s: empty source_label", a.ID)
		}
	}
	for _, a := range c.Accounts {
		if len(a.Payers) > 0 && a.Type != "card" {
			add("account %s: payers is only valid on card accounts", a.ID)
		}
		for prop, payer := range a.Payers {
			if !props[prop] {
				add("account %s: payers has unknown property %q", a.ID, prop)
			}
			p, ok := accts[payer]
			if !ok {
				add("account %s: payer %q is not a configured account", a.ID, payer)
			} else if p.Type != "checking" {
				add("account %s: payer %q must be a checking account", a.ID, payer)
			}
		}
	}
	return errors.Join(errs...)
}

// Start returns the books start date, if one is configured. Rows dated
// before it are skipped on import and can be removed with rentbook trim.
func (c *Config) Start() (time.Time, bool) {
	if c.BooksStart == "" {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", c.BooksStart)
	return t, err == nil
}

// Account returns the account with the given id.
func (c *Config) Account(id string) (Account, bool) {
	for _, a := range c.Accounts {
		if a.ID == id {
			return a, true
		}
	}
	return Account{}, false
}
