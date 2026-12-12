// Package manifest parses and validates belay.toml and the local config.
package manifest

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// Group is one optional group: a repo-relative directory whose packages are
// deployed only when the group is selected.
type Group struct {
	// Dir is the repo-relative directory of the group. Empty means the group
	// name.
	Dir string `toml:"dir"`
}

// DirFor returns the repo-relative directory of the group.
func (g Group) DirFor(name string) string {
	if g.Dir == "" {
		return name
	}
	return g.Dir
}

// Config is the optional belay.toml, after merging with the local config.
type Config struct {
	// Shared lists packages (all their directories become real) or "~/path"
	// target directories (that directory becomes real).
	Shared []string `toml:"shared"`
	// Skip adds basename globs to the built-in junk list.
	Skip []string `toml:"skip"`
	// Optional declares optional groups by name.
	Optional map[string]Group `toml:"optional"`
	// Repo is a local-only repo root used when no belay.toml is found by
	// walking up from the current directory. It is never part of the repo
	// config.
	Repo string `toml:"repo"`
}

// Default returns the configuration used when there is no belay.toml.
func Default() *Config { return &Config{} }

// Load reads a repo config file. A missing file is not an error: it yields the
// defaults.
func Load(path string) (*Config, error) { return load(path, false) }

// LoadLocal reads the local config file. A missing file is not an error: it
// yields an empty config.
func LoadLocal(path string) (*Config, error) { return load(path, true) }

func load(path string, local bool) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Default(), nil
		}
		return nil, err
	}
	return parse(string(data), path, local)
}

// Parse decodes and validates repo config text.
func Parse(text string) (*Config, error) { return parse(text, "belay.toml", false) }

// ParseLocal decodes and validates local config text.
func ParseLocal(text string) (*Config, error) { return parse(text, "local config", true) }

func parse(text, source string, local bool) (*Config, error) {
	c := &Config{}
	md, err := toml.Decode(text, c)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", source, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return nil, fmt.Errorf("%s: unknown key %s", source, strings.Join(keys, ", "))
	}
	if md.IsDefined("repo") && !local {
		return nil, fmt.Errorf("%s: repo is only allowed in the local config", source)
	}
	if err := c.validate(source); err != nil {
		return nil, err
	}
	return c, nil
}

// Validate checks the structural rules that do not depend on the filesystem.
func (c *Config) Validate() error { return c.validate("belay.toml") }

func (c *Config) validate(source string) error {
	names := make([]string, 0, len(c.Optional))
	for name := range c.Optional {
		names = append(names, name)
	}
	sort.Strings(names)
	dirs := map[string]string{}
	for _, name := range names {
		if name == "" {
			return fmt.Errorf("%s: optional group name must not be empty", source)
		}
		dir := c.Optional[name].DirFor(name)
		if err := checkRelDir(dir); err != nil {
			return fmt.Errorf("%s: optional group %q: %w", source, name, err)
		}
		if prev, ok := dirs[dir]; ok {
			return fmt.Errorf("%s: optional groups %q and %q share directory %q", source, prev, name, dir)
		}
		dirs[dir] = name
	}
	for _, s := range c.Shared {
		if s == "" {
			return fmt.Errorf("%s: empty shared entry", source)
		}
	}
	return nil
}

func checkRelDir(dir string) error {
	if dir == "." || strings.HasPrefix(dir, "/") {
		return fmt.Errorf("must be a repo-relative directory, got %q", dir)
	}
	for _, part := range strings.Split(strings.ReplaceAll(dir, "\\", "/"), "/") {
		if part == ".." {
			return fmt.Errorf("must be a repo-relative directory, got %q", dir)
		}
	}
	return nil
}

// Merge folds a local config onto the repo config. shared and skip
// concatenate; optional groups merge per name, with a local dir winning. The
// local-only repo key is not merged.
func (c *Config) Merge(local *Config) {
	if local == nil {
		return
	}
	c.Shared = append(c.Shared, local.Shared...)
	c.Skip = append(c.Skip, local.Skip...)
	for name, g := range local.Optional {
		cur := c.Optional[name]
		if g.Dir != "" {
			cur.Dir = g.Dir
		}
		if c.Optional == nil {
			c.Optional = map[string]Group{}
		}
		c.Optional[name] = cur
	}
}
