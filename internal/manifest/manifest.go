// Package manifest parses and validates belay.toml and the local config.
package manifest

import (
	"fmt"
	"os"
	"path/filepath"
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
	// Links are extra placements deployed with the group: target -> source.
	Links map[string]string `toml:"links"`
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
	// Links are extra placements always deployed when no positional names
	// restrict the run: target -> source.
	Links map[string]string `toml:"links"`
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
		if err := checkLinks(c.Optional[name].Links); err != nil {
			return fmt.Errorf("%s: optional group %q: %w", source, name, err)
		}
	}
	for _, s := range c.Shared {
		if s == "" {
			return fmt.Errorf("%s: empty shared entry", source)
		}
	}
	if err := checkLinks(c.Links); err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	return nil
}

// checkLinks validates a target -> source link table.
func checkLinks(links map[string]string) error {
	targets := make([]string, 0, len(links))
	for target := range links {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	for _, target := range targets {
		if !strings.HasPrefix(target, "~/") && !filepath.IsAbs(target) {
			return fmt.Errorf("link target %q must be ~/... or absolute", target)
		}
		if target == "~/" {
			return fmt.Errorf("link target %q must name a path below home", target)
		}
		source := links[target]
		if source == "" {
			return fmt.Errorf("link %q: empty source", target)
		}
		if strings.HasPrefix(source, "~/") || filepath.IsAbs(source) {
			continue
		}
		if err := checkRelPath(source); err != nil {
			return fmt.Errorf("link %q: %w", target, err)
		}
	}
	return nil
}

func checkRelPath(path string) error {
	if path == "." {
		return fmt.Errorf("must be a repo-relative path, got %q", path)
	}
	for _, part := range strings.Split(strings.ReplaceAll(path, "\\", "/"), "/") {
		if part == ".." {
			return fmt.Errorf("must be a repo-relative path, got %q", path)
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
	mergeLinks(&c.Links, local.Links)
	for name, g := range local.Optional {
		cur := c.Optional[name]
		if g.Dir != "" {
			cur.Dir = g.Dir
		}
		mergeLinks(&cur.Links, g.Links)
		if c.Optional == nil {
			c.Optional = map[string]Group{}
		}
		c.Optional[name] = cur
	}
}

// mergeLinks folds src onto dst, with src winning on the same target.
func mergeLinks(dst *map[string]string, src map[string]string) {
	if len(src) == 0 {
		return
	}
	if *dst == nil {
		*dst = map[string]string{}
	}
	for target, source := range src {
		(*dst)[target] = source
	}
}
