// Package manifest parses and validates belay.toml.
package manifest

import (
	"fmt"
	"os"
	"sort"

	"github.com/BurntSushi/toml"
)

// Manifest is the parsed belay.toml.
type Manifest struct {
	// Skip lists basename globs applied while expanding every [files] source.
	Skip     []string           `toml:"skip"`
	Groups   map[string]Group   `toml:"groups"`
	Profiles map[string]Profile `toml:"profiles"`
}

// Group is a named set of links and file trees.
type Group struct {
	// Link maps a target path to a repo-relative source; the target becomes one symlink.
	Link map[string]string `toml:"link"`
	// Files maps a target directory to a repo-relative source directory; every file
	// below the source gets its own symlink at the mirrored path.
	Files map[string]string `toml:"files"`
	// Skip extends the global skip list for this group.
	Skip []string `toml:"skip"`
}

// Profile adds groups on top of the default set.
type Profile struct {
	Groups map[string]Group `toml:"groups"`
}

// Load reads and validates a manifest file.
func Load(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(string(data))
}

// Parse decodes and validates manifest text.
func Parse(text string) (*Manifest, error) {
	m := &Manifest{}
	if _, err := toml.Decode(text, m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return m, nil
}

// Validate checks the structural rules that do not depend on the filesystem.
func (m *Manifest) Validate() error {
	for name, g := range m.Groups {
		if name == "" {
			return fmt.Errorf("manifest: empty group name")
		}
		if err := g.validate(); err != nil {
			return fmt.Errorf("manifest: group %q: %w", name, err)
		}
	}
	for name, p := range m.Profiles {
		if name == "" {
			return fmt.Errorf("manifest: empty profile name")
		}
		for gname, g := range p.Groups {
			if gname == "" {
				return fmt.Errorf("manifest: profile %q: empty group name", name)
			}
			if err := g.validate(); err != nil {
				return fmt.Errorf("manifest: profile %q group %q: %w", name, gname, err)
			}
		}
	}
	return nil
}

func (g Group) validate() error {
	for target, source := range g.Link {
		if target == "" || source == "" {
			return fmt.Errorf("link entry with empty target or source")
		}
	}
	for target, source := range g.Files {
		if target == "" || source == "" {
			return fmt.Errorf("files entry with empty target or source")
		}
	}
	return nil
}

// GroupNames returns the sorted group names defined at the top level.
func (m *Manifest) GroupNames() []string {
	names := make([]string, 0, len(m.Groups))
	for name := range m.Groups {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ProfileNames returns the sorted profile names.
func (m *Manifest) ProfileNames() []string {
	names := make([]string, 0, len(m.Profiles))
	for name := range m.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
