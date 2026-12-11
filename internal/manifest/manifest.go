// Package manifest parses and validates belay.toml.
package manifest

import (
	"fmt"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// DefaultPersonal is the personal package directory used when belay.toml does
// not name one.
const DefaultPersonal = "personal"

// Config is the optional belay.toml.
type Config struct {
	// Personal is the repo-relative directory holding personal packages.
	Personal string `toml:"personal"`
	// Shared lists packages (all their directories become real) or "~/path"
	// target directories (that directory becomes real).
	Shared []string `toml:"shared"`
	// Skip adds basename globs to the built-in junk list.
	Skip []string `toml:"skip"`
}

// Default returns the configuration used when there is no belay.toml.
func Default() *Config { return &Config{Personal: DefaultPersonal} }

// Load reads a config file. A missing file is not an error: it yields the
// defaults.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Default(), nil
		}
		return nil, err
	}
	return Parse(string(data))
}

// Parse decodes and validates config text.
func Parse(text string) (*Config, error) {
	c := &Config{}
	md, err := toml.Decode(text, c)
	if err != nil {
		return nil, fmt.Errorf("parse belay.toml: %w", err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return nil, fmt.Errorf("belay.toml: unknown key %s", strings.Join(keys, ", "))
	}
	if c.Personal == "" {
		c.Personal = DefaultPersonal
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// Validate checks the structural rules that do not depend on the filesystem.
func (c *Config) Validate() error {
	if c.Personal == "." || strings.HasPrefix(c.Personal, "/") || strings.Contains(c.Personal, "..") {
		return fmt.Errorf("belay.toml: personal must be a repo-relative directory, got %q", c.Personal)
	}
	for _, s := range c.Shared {
		if s == "" {
			return fmt.Errorf("belay.toml: empty shared entry")
		}
	}
	return nil
}
