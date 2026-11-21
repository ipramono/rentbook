package fixtures

import (
	"os"

	"gopkg.in/yaml.v3"
)

// DecisionsFile is the shape of the generated decisions.yaml.
type DecisionsFile struct {
	ClosedQuarters []string        `yaml:"closed_quarters"`
	Decisions      []FixtureAnswer `yaml:"decisions"`
}

// FixtureAnswer is one replayed owner decision, located by file:line.
type FixtureAnswer struct {
	At       string `yaml:"at"`
	TxnID    string `yaml:"txn_id"`
	Property string `yaml:"property"`
	Period   string `yaml:"period"`
	Note     string `yaml:"note"`
}

// LoadDecisions reads a generated decisions.yaml.
func LoadDecisions(path string) (*DecisionsFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f DecisionsFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	return &f, nil
}
