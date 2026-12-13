package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/sfrieds3/belay/internal/manifest"
	"github.com/sfrieds3/belay/internal/plan"
)

// repoRun is one resolved repo with its merged config and selection.
type repoRun struct {
	Root     string
	Config   *manifest.Config
	With     []string
	Packages []string
}

// repoRoots resolves the repos to run: explicit -C flags, else the active
// profile's repos, else the local config's repos, else one repo found by
// resolve.
func repoRoots(dirs []string, local *manifest.Config, profile, home string) ([]string, error) {
	var raw []string
	switch {
	case len(dirs) > 0:
		raw = dirs
	case profile != "" && local != nil && len(local.Profiles[profile].Repos) > 0:
		raw = local.Profiles[profile].Repos
	case local != nil && len(local.Repos) > 0:
		raw = local.Repos
	default:
		repo, err := resolve("", local)
		if err != nil {
			return nil, err
		}
		return []string{repo}, nil
	}
	seen := map[string]bool{}
	roots := make([]string, 0, len(raw))
	for _, r := range raw {
		abs, err := filepath.Abs(manifest.ExpandHome(r, home))
		if err != nil {
			return nil, err
		}
		abs = filepath.Clean(abs)
		if seen[abs] {
			continue
		}
		info, err := os.Stat(abs)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s: not a directory", abs)
		}
		seen[abs] = true
		roots = append(roots, abs)
	}
	return roots, nil
}

// repoRuns loads each repo's config, merges the local config (globally and
// per-repo), and applies the active profile's selection.
func repoRuns(roots []string, local *manifest.Config, profile string, home string) ([]repoRun, error) {
	runs := make([]repoRun, 0, len(roots))
	for _, root := range roots {
		cfg, err := manifest.Load(filepath.Join(root, manifest.RepoConfigRel))
		if err != nil {
			return nil, err
		}
		cfg.Merge(local)
		if local != nil {
			cfg.Merge(local.ProjectFor(root, home))
		}
		var prof manifest.Profile
		if profile != "" {
			prof = cfg.Profiles[profile]
			if local != nil {
				if lp, ok := local.Profiles[profile]; ok {
					prof.With = append(append([]string{}, lp.With...), prof.With...)
					prof.Packages = append(append([]string{}, lp.Packages...), prof.Packages...)
				}
			}
		}
		runs = append(runs, repoRun{Root: root, Config: cfg, With: prof.With, Packages: prof.Packages})
	}
	return runs, nil
}

// profileDefined reports whether the active profile exists in the local config
// or any repo config.
func profileDefined(name string, local *manifest.Config, runs []repoRun) bool {
	if local != nil {
		if _, ok := local.Profiles[name]; ok {
			return true
		}
	}
	for _, r := range runs {
		if _, ok := r.Config.Profiles[name]; ok {
			return true
		}
	}
	return false
}

// hasLinks reports whether a config carries link tables.
func hasLinks(c *manifest.Config) bool {
	if c == nil {
		return false
	}
	if len(c.Links) > 0 {
		return true
	}
	for _, g := range c.Optional {
		if len(g.Links) > 0 {
			return true
		}
	}
	return false
}

// names returns the sorted, de-duplicated package and group names across repos.
func names(runs []repoRun) ([]string, error) {
	seen := map[string]bool{}
	for _, r := range runs {
		list, err := plan.Names(r.Root, r.Config)
		if err != nil {
			return nil, err
		}
		for _, name := range list {
			seen[name] = true
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}
