// Package manifest parses .belay/config.toml and the local config.
package manifest

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// RepoConfigRel is the repo config path relative to a repo root.
const RepoConfigRel = ".belay/config.toml"

// AllGroups is the selection keyword for every optional group, not a group name.
const AllGroups = "all"

// Group is one optional group: a repo-relative directory whose packages are
// deployed only when the group is selected.
type Group struct {
	// Dir is the repo-relative directory of the group. Empty means the group
	// name.
	Dir string `toml:"dir"`
	// Links are extra placements deployed with the group: target -> source.
	Links map[string]string `toml:"links"`
	// When adds the group to the default selection on matching machines.
	When *Condition `toml:"when"`
}

// ValidateGroupName rejects empty names and the all-groups selection keyword.
func ValidateGroupName(name string) error {
	switch name {
	case "":
		return fmt.Errorf("optional group name must not be empty")
	case AllGroups:
		return fmt.Errorf("optional group %q is reserved for --with all", name)
	}
	return nil
}

// Condition matches a machine when at least one field is set and all set
// fields match exactly. An absent or empty condition leaves a group manual.
type Condition struct {
	OS       *string `toml:"os"`
	Hostname *string `toml:"hostname"`
}

// Matches reports whether the condition selects the given machine.
func (c *Condition) Matches(goos, hostname string) bool {
	return c != nil && (c.OS != nil || c.Hostname != nil) &&
		(c.OS == nil || *c.OS == goos) && (c.Hostname == nil || *c.Hostname == hostname)
}

func (c *Condition) validate() error {
	if c == nil {
		return nil
	}
	if c.OS != nil && strings.TrimSpace(*c.OS) == "" {
		return fmt.Errorf("when.os must not be empty")
	}
	if c.Hostname != nil && strings.TrimSpace(*c.Hostname) == "" {
		return fmt.Errorf("when.hostname must not be empty")
	}
	return nil
}

// DirFor returns the repo-relative directory of the group.
func (g Group) DirFor(name string) string {
	if g.Dir == "" {
		return name
	}
	return g.Dir
}

// Profile is a named selection. In a repo config it selects packages and
// groups within that repo; in the local config it may also choose the repos to
// run.
type Profile struct {
	// Repos are default repo roots for the profile (local config only).
	Repos []string `toml:"repos"`
	// With deploys optional groups.
	With []string `toml:"with"`
	// Packages restricts the run to these packages or groups.
	Packages []string `toml:"packages"`
}

// Config is .belay/config.toml or the local config, after merging.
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
	// Profiles are named selections.
	Profiles map[string]Profile `toml:"profiles"`

	// Repo is a local-only repo root used when no .belay/config.toml is found
	// by walking up from the current directory. It is superseded by Repos.
	Repo string `toml:"repo"`
	// Repos are the default repo roots to run (local config only).
	Repos []string `toml:"repos"`
	// Profile is the active profile name (local config only).
	Profile string `toml:"profile"`
	// Projects scopes local overrides to one repo root, keyed by path.
	Projects map[string]*Config `toml:"projects"`
}

// Default returns the configuration used when there is no repo config.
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
func Parse(text string) (*Config, error) { return parse(text, RepoConfigRel, false) }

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
	if !local {
		for _, key := range []string{"repo", "repos", "profile", "projects"} {
			if md.IsDefined(key) {
				return nil, fmt.Errorf("%s: %s is only allowed in the local config", source, key)
			}
		}
	}
	if err := c.validate(source, local); err != nil {
		return nil, err
	}
	return c, nil
}

// Validate checks the structural rules that do not depend on the filesystem.
func (c *Config) Validate() error { return c.validate(RepoConfigRel, false) }

func (c *Config) validate(source string, local bool) error {
	names := make([]string, 0, len(c.Optional))
	for name := range c.Optional {
		names = append(names, name)
	}
	sort.Strings(names)
	dirs := map[string]string{}
	for _, name := range names {
		if err := ValidateGroupName(name); err != nil {
			return fmt.Errorf("%s: %w", source, err)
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
		if err := c.Optional[name].When.validate(); err != nil {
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
	for _, r := range c.Repos {
		if r == "" {
			return fmt.Errorf("%s: empty repos entry", source)
		}
	}
	if err := validateProfiles(source, c.Profiles, local); err != nil {
		return err
	}
	for key, p := range c.Projects {
		if key == "" {
			return fmt.Errorf("%s: empty projects key", source)
		}
		if p == nil {
			continue
		}
		if p.Repo != "" || len(p.Repos) > 0 || p.Profile != "" || len(p.Projects) > 0 || len(p.Profiles) > 0 {
			return fmt.Errorf("%s: projects[%q] may only set shared, skip, optional, links", source, key)
		}
		if err := p.validate(fmt.Sprintf("%s: projects[%q]", source, key), true); err != nil {
			return err
		}
	}
	return nil
}

func validateProfiles(source string, profiles map[string]Profile, local bool) error {
	names := make([]string, 0, len(profiles))
	for name := range profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := profiles[name]
		if name == "" {
			return fmt.Errorf("%s: profile name must not be empty", source)
		}
		if !local && len(p.Repos) > 0 {
			return fmt.Errorf("%s: profile %q: repos is only allowed in the local config", source, name)
		}
		for _, r := range p.Repos {
			if r == "" {
				return fmt.Errorf("%s: profile %q: empty repos entry", source, name)
			}
		}
		for _, w := range p.With {
			if w == "" {
				return fmt.Errorf("%s: profile %q: empty with entry", source, name)
			}
		}
		for _, pkg := range p.Packages {
			if pkg == "" {
				return fmt.Errorf("%s: profile %q: empty packages entry", source, name)
			}
		}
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
// concatenate; optional groups merge per name. A local dir or when replaces
// the repo value. The local-only keys are not merged.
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
		if g.When != nil {
			cur.When = g.When
		}
		mergeLinks(&cur.Links, g.Links)
		if c.Optional == nil {
			c.Optional = map[string]Group{}
		}
		c.Optional[name] = cur
	}
}

// ProjectFor returns the local overrides scoped to repo, if any. Keys match
// after expanding a leading ~ and making both paths absolute.
func (c *Config) ProjectFor(repo, home string) *Config {
	if c == nil {
		return nil
	}
	want := NormalizeRepo(repo, home)
	for key, p := range c.Projects {
		if NormalizeRepo(key, home) == want {
			return p
		}
	}
	return nil
}

// NormalizeRepo expands a leading ~ and returns an absolute, clean path.
func NormalizeRepo(path, home string) string {
	path = ExpandHome(path, home)
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return filepath.Clean(path)
}

// ExpandHome replaces a leading ~ with home.
func ExpandHome(path, home string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	if home == "" {
		var err error
		if home, err = os.UserHomeDir(); err != nil {
			return path
		}
	}
	return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/"))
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
