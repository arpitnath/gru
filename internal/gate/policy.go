package gate

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

const defaultCeiling = 200

// Policy is what a human allows. gru reads it and never writes it.
type Policy struct {
	Ceiling      int `yaml:"ceiling"`
	Environments map[string]struct {
		Methods []string `yaml:"methods"`
	} `yaml:"environments"`
	Hosts struct {
		Allow []string `yaml:"allow"`
		Deny  []string `yaml:"deny"`
	} `yaml:"hosts"`
	Secrets map[string]struct {
		Hosts   []string `yaml:"hosts"`
		Scripts string   `yaml:"scripts"`
	} `yaml:"secrets"`
}

// DefaultPolicyPath is outside any collection, where an agent working in a repository has no reason to write.
func DefaultPolicyPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "gru", "policy.yml")
}

// loadPolicy reads the policy. No file means the defaults. A file that cannot be understood is an error,
// because a broken policy must not behave like no policy.
func loadPolicy(path string) (Policy, error) {
	policy := Policy{Ceiling: defaultCeiling}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || path == "" {
		return policy, nil
	}
	if err != nil {
		return policy, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&policy); err != nil {
		return policy, err
	}
	if policy.Ceiling <= 0 {
		policy.Ceiling = defaultCeiling
	}
	return policy, nil
}
