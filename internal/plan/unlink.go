package plan

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/sfrieds3/belay/internal/manageddir"
)

// Unlink plans only removals for explicitly named packages or groups. It uses
// observed destinations, so it can undo both folded and unfolded placements
// even when the repos in this run would now fold differently.
func Unlink(opts Options) (*Plan, error) {
	if len(opts.Packages) == 0 {
		return nil, fmt.Errorf("unlink requires at least one package or group")
	}
	opts.With = nil
	opts.Pending = nil
	opts.Repos = append([]RepoSpec(nil), opts.Repos...)
	for i := range opts.Repos {
		opts.Repos[i].With = nil
		opts.Repos[i].Packages = nil
	}
	p, err := newPlanner(opts)
	if err != nil {
		return nil, err
	}
	s := unlinkScan{
		planner: p,
		inventory: linkInventory{
			l: p.l, owners: p.l.sourceOwners(),
			dirs: directoryScan{home: p.home, checked: map[string]bool{}},
		},
		removed:  map[string]bool{},
		required: p.l.requiredDirs(p.selected),
	}
	if err := s.scan(); err != nil {
		return nil, err
	}
	if err := s.emptyDirs(); err != nil {
		return nil, err
	}
	return &Plan{Actions: s.actions, Packages: p.l.pkgs}, nil
}

type unlinkScan struct {
	*planner
	inventory linkInventory
	actions   []Action
	removed   map[string]bool
	required  map[string]bool
}

func (s *unlinkScan) scan() error {
	// Check package placements and stale links directly inside known layout
	// directories, but do not recurse through unrelated parts of home.
	dirs := s.l.inventoryDirs()
	for dir := range dirs {
		real, err := s.inventory.dirs.real(dir)
		if err != nil {
			return err
		}
		if !real {
			continue
		}
		entries, err := listDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := s.observe(filepath.Join(dir, entry.Name()), entry.Type()); err != nil {
				return err
			}
		}
	}
	for _, cl := range s.l.config {
		if dirs[filepath.Dir(cl.target)] || !s.selected[cl.owner] || cl.target == s.home {
			continue
		}
		if err := s.observeExplicit(cl.target); err != nil {
			return err
		}
	}
	sort.Slice(s.actions, func(i, j int) bool { return s.actions[i].Target < s.actions[j].Target })
	return nil
}

func (s *unlinkScan) observeExplicit(target string) error {
	real, err := s.inventory.dirs.real(filepath.Dir(target))
	if err != nil || !real {
		return err
	}
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.observe(target, info.Mode())
}

func (s *unlinkScan) observe(target string, mode os.FileMode) error {
	if target == s.home {
		return nil
	}
	link, planned := s.planned[target]
	expected := (planned && s.selected[link.pkg]) || s.required[target]
	switch {
	case mode&os.ModeSymlink != 0:
		dest, err := resolveLink(target)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if s.selectsLink(target, dest, link) {
			s.actions = append(s.actions, Action{Type: UnlinkLink, Target: target, Source: dest, Home: s.home})
			s.removed[target] = true
		} else if expected && dest != link.source {
			s.conflict(target, "symlink does not belong to the selected packages or groups")
		}
	case !mode.IsDir() && expected:
		s.conflict(target, "target exists and is not a symlink")
	}
	return nil
}

func (s *unlinkScan) selectsLink(target, dest string, link linkEntry) bool {
	if !s.owns(dest) {
		return false
	}
	// Explicit links are never attributed to packages merely because their
	// source is inside a package. A named group owns its exact config links.
	if link.config {
		return s.selected[link.pkg] && link.source == dest
	}
	o, ok := s.inventory.linkOwner(target, dest)
	return ok && s.selected[o]
}

func (s *unlinkScan) conflict(target, detail string) {
	s.actions = append(s.actions, Action{Type: Conflict, Target: target, Detail: detail})
}

func (s *unlinkScan) emptyDirs() error {
	candidates := map[string]bool{}
	for target := range s.removed {
		for dir := filepath.Dir(target); dir != s.home && pathWithin(dir, s.home) && !candidates[dir]; dir = filepath.Dir(dir) {
			candidates[dir] = true
		}
	}
	sorted := make([]string, 0, len(candidates))
	for dir := range candidates {
		sorted = append(sorted, dir)
	}
	// Children sort after their parents lexically; remove them first.
	sort.Sort(sort.Reverse(sort.StringSlice(sorted)))
	for _, dir := range sorted {
		if !manageddir.IsMarked(dir) {
			continue
		}
		entries, err := listDir(dir)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
			return !s.removed[filepath.Join(dir, entry.Name())]
		}) {
			s.actions = append(s.actions, Action{Type: RemoveDir, Target: dir, Home: s.home})
			s.removed[dir] = true
		}
	}
	return nil
}

// UnlinkParentIsReal rechecks that the target's parent still exists and that
// getting there does not cross a symlink beneath the trusted home root (or
// any symlink at all for targets outside home).
func UnlinkParentIsReal(a Action) (bool, error) {
	if a.Home == "" || a.Target == a.Home {
		return false, nil
	}
	return (directoryScan{home: a.Home, checked: map[string]bool{}}).real(filepath.Dir(a.Target))
}
