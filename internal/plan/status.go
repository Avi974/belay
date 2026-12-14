package plan

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"syscall"
)

// ObservedLink describes a deployed symlink. Repo is empty for foreign links.
// Package is empty when a repo-owned link cannot be attributed to a known package.
type ObservedLink struct {
	Target, Destination string
	Repo, Package       string
	Dangling            bool
}

// Report compares the selected deployment with the current link inventory.
type Report struct {
	Actions []Action
	Links   []ObservedLink
}

// Status inspects the full layout of the supplied repos and computes the plan
// for the selected packages. It never applies actions or proposes adoption.
func Status(opts Options) (*Report, error) {
	opts.Adopt = false
	p, err := newPlanner(opts)
	if err != nil {
		return nil, err
	}
	actions, err := p.actions()
	if err != nil {
		return nil, err
	}
	links, err := p.l.inventory()
	if err != nil {
		return nil, err
	}
	return &Report{Actions: actions, Links: links}, nil
}

// inventory visits the direct entries of layout directories that exist on
// disk, stopping at symlinks. Home is a scan root for repo-owned links, not
// for unrelated links. Outside home, only explicit config targets are checked.
func (l *layout) inventory() ([]ObservedLink, error) {
	s := linkInventory{l: l, owners: l.sourceOwners(), dirs: directoryScan{home: l.home, checked: map[string]bool{}}}
	for dir := range l.inventoryDirs() {
		if err := s.scanDir(dir); err != nil {
			return nil, err
		}
	}
	if err := s.scanExplicitTargets(); err != nil {
		return nil, err
	}
	sort.Slice(s.links, func(i, j int) bool {
		a, b := s.links[i], s.links[j]
		if a.Repo != b.Repo {
			return a.Repo < b.Repo
		}
		if a.Package != b.Package {
			return a.Package < b.Package
		}
		return a.Target < b.Target
	})
	return s.links, nil
}

func (l *layout) inventoryDirs() map[string]bool {
	parents := map[string]bool{l.home: true}
	for path, n := range l.nodes {
		if !pathWithin(path, l.home) {
			continue
		}
		if !n.isDir || n.config {
			path = filepath.Dir(path)
		}
		for pathWithin(path, l.home) && !parents[path] {
			parents[path] = true
			path = filepath.Dir(path)
		}
	}
	return parents
}

// sourceOwners indexes repo and package roots for attributing links by their
// actual destination, even when it doesn't match today's folded layout.
func (l *layout) sourceOwners() map[string]owner {
	owners := make(map[string]owner, len(l.repos)+len(l.pkgs))
	for i, root := range l.repos {
		owners[root] = owner{repo: i}
	}
	for _, pkg := range l.pkgs {
		if _, repoRoot := owners[pkg.Dir]; !repoRoot {
			owners[pkg.Dir] = owner{repo: pkg.Repo, name: pkg.Name}
		}
	}
	return owners
}

type linkInventory struct {
	l      *layout
	owners map[string]owner
	dirs   directoryScan
	links  []ObservedLink
}

func (s *linkInventory) scanDir(dir string) error {
	real, err := s.dirs.real(dir)
	if err != nil || !real {
		return err
	}
	entries, err := listDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		target := filepath.Join(dir, entry.Name())
		_, inLayout := s.l.nodes[target]
		if err := s.add(target, dir != s.l.home || inLayout || s.l.real[target]); err != nil {
			return err
		}
	}
	return nil
}

func (s *linkInventory) scanExplicitTargets() error {
	for _, cl := range s.l.config {
		if pathWithin(cl.target, s.l.home) && cl.target != s.l.home {
			continue // covered by the directory scan
		}
		info, err := os.Lstat(cl.target)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if err := s.add(cl.target, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *linkInventory) add(target string, includeForeign bool) error {
	dest, err := resolveLink(target)
	if err != nil {
		return err
	}
	link := ObservedLink{Target: target, Destination: dest}
	if o, ok := s.linkOwner(target, dest); ok {
		link.Repo, link.Package = s.l.repos[o.repo], o.name
	} else if !includeForeign {
		return nil
	}
	if _, err := os.Stat(target); err != nil {
		if !os.IsNotExist(err) && !errors.Is(err, syscall.ELOOP) && !errors.Is(err, syscall.ENOTDIR) {
			return err
		}
		link.Dangling = true
	}
	s.links = append(s.links, link)
	return nil
}

func (s *linkInventory) linkOwner(target, dest string) (owner, bool) {
	if l, ok := s.l.links[target]; ok && l.source == dest {
		return l.pkg, true // includes explicit links to sources outside the repos
	}
	for path := dest; ; path = filepath.Dir(path) {
		if o, ok := s.owners[path]; ok {
			return o, true
		}
		if filepath.Dir(path) == path {
			return owner{}, false
		}
	}
}
