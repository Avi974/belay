package plan

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sfrieds3/belay/internal/manifest"
)

// ActionType is what a plan wants to do with one path.
type ActionType string

const (
	// Create makes a new symlink (or a missing directory).
	Create ActionType = "create"
	// Relink replaces one of our symlinks that points at the wrong place.
	Relink ActionType = "relink"
	// Migrate replaces one of our folded directory symlinks with a real directory.
	Migrate ActionType = "migrate"
	// Replace folds a real directory holding only our matching or stale links.
	Replace ActionType = "replace"
	// Adopt moves an existing real file or directory into the link source,
	// then creates the link.
	Adopt ActionType = "adopt"
	// Prune removes one of our symlinks that is dangling or no longer planned.
	Prune ActionType = "prune"
	// UnlinkLink removes a selected package or group symlink.
	UnlinkLink ActionType = "unlink"
	// RemoveDir removes an empty directory that belay created.
	RemoveDir ActionType = "rmdir"
	// Conflict is a path belay refuses to touch.
	Conflict ActionType = "conflict"
	// Missing is a config link whose source does not exist. It changes
	// nothing and is not an error.
	Missing ActionType = "missing"
)

// Action is one planned filesystem change.
type Action struct {
	Type   ActionType
	Target string
	Source string
	Detail string
	Home   string // trusted home root for unlink actions
}

// Changed reports whether applying the action modifies the filesystem.
func (a Action) Changed() bool {
	switch a.Type {
	case Create, Relink, Migrate, Replace, Adopt, Prune, UnlinkLink, RemoveDir:
		return true
	}
	return false
}

// IsConflict reports whether the action is a refusal.
func (a Action) IsConflict() bool { return a.Type == Conflict }

// Options controls plan construction.
type Options struct {
	// Repos are the repos to plan together. Targets are folded across all of
	// them, so they must share one home.
	Repos []RepoSpec
	Home  string
	// With and Packages are command-line selections applied to every repo.
	// Packages overrides any per-repo profile packages.
	With     []string
	Packages []string
	// NoPrune keeps stale links in place.
	NoPrune bool
	// Adopt moves existing real files and directories into their link
	// sources instead of reporting a conflict.
	Adopt bool
	// Pending is a real target about to be added to the repo: the plan reads
	// its source as already holding the target's contents and adopts the
	// target (and any real entries below it) instead of conflicting.
	Pending *Pending
}

// Plan is an ordered set of actions.
type Plan struct {
	Actions []Action
	// Packages is the discovered package list, for callers that report on it.
	Packages []Package
}

// HasConflicts reports whether any action is a conflict.
func (p *Plan) HasConflicts() bool {
	for _, a := range p.Actions {
		if a.IsConflict() {
			return true
		}
	}
	return false
}

// HasChanges reports whether anything would change on disk.
func (p *Plan) HasChanges() bool {
	for _, a := range p.Actions {
		if a.Changed() {
			return true
		}
	}
	return false
}

// Names returns the repo's package and optional group names, sorted. It is
// used by shell completion and reports nothing about the current filesystem.
func Names(repo string, cfg *manifest.Config) ([]string, error) {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return nil, err
	}
	pkgs, err := discover(nil, repo, cfg.Optional)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(pkgs)+len(cfg.Optional))
	for _, p := range pkgs {
		names = append(names, p.Name)
	}
	for name := range cfg.Optional {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// Discover returns the repo's packages, sorted by name.
func Discover(repo string, cfg *manifest.Config) ([]Package, error) {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return nil, err
	}
	return discover(nil, repo, cfg.Optional)
}

// Build computes the plan for the selected packages of every repo.
func Build(opts Options) (*Plan, error) {
	p, err := newPlanner(opts)
	if err != nil {
		return nil, err
	}
	actions, err := p.actions()
	if err != nil {
		return nil, err
	}
	return &Plan{Actions: actions, Packages: p.l.pkgs}, nil
}

func newPlanner(opts Options) (*planner, error) {
	if len(opts.Repos) == 0 {
		return nil, fmt.Errorf("at least one repo is required")
	}
	repos := make([]RepoSpec, len(opts.Repos))
	for i, rs := range opts.Repos {
		root, err := filepath.Abs(rs.Root)
		if err != nil {
			return nil, err
		}
		rs.Root = root
		if rs.Config == nil {
			rs.Config = manifest.Default()
		}
		repos[i] = rs
	}
	home := opts.Home
	if home == "" {
		home = os.Getenv("HOME")
	}
	if home == "" {
		return nil, fmt.Errorf("home directory is required")
	}
	home, err := filepath.Abs(home)
	if err != nil {
		return nil, err
	}
	l, err := buildLayout(repos, home, newOverlay(opts.Pending))
	if err != nil {
		return nil, err
	}
	selected, err := l.selectPackages(repos, opts.With, opts.Packages)
	if err != nil {
		return nil, err
	}
	if len(opts.Packages) == 0 {
		l.selectAutomaticGroups(repos, selected)
	}
	return &planner{
		l:         l,
		home:      home,
		repos:     l.repos,
		selected:  selected,
		planned:   l.links,
		migrating: map[string]bool{},
		blocked:   map[string]bool{},
		replacing: map[string]bool{},
		adopting:  map[string]bool{},
		adopt:     opts.Adopt,
		noPrune:   opts.NoPrune,
		pending:   opts.Pending,
		skipPrune: map[string]bool{},
	}, nil
}

type planner struct {
	l        *layout
	home     string
	repos    []string
	selected map[owner]bool

	planned   map[string]linkEntry
	migrating map[string]bool
	blocked   map[string]bool
	replacing map[string]bool
	adopting  map[string]bool
	adopt     bool
	noPrune   bool
	pending   *Pending
	skipPrune map[string]bool
}

func (p *planner) actions() ([]Action, error) {
	var dirActions []Action
	required := p.l.requiredDirs(p.selected)
	dirs := make([]string, 0, len(required))
	for d := range required {
		dirs = append(dirs, d)
	}
	sort.Slice(dirs, func(i, j int) bool {
		di := strings.Count(dirs[i], string(filepath.Separator))
		dj := strings.Count(dirs[j], string(filepath.Separator))
		if di != dj {
			return di < dj
		}
		return dirs[i] < dirs[j]
	})
	for _, dir := range dirs {
		if underAny(dir, p.blocked) {
			continue
		}
		p.skipPrune[dir] = true
		if p.underMigrating(dir) {
			dirActions = append(dirActions, Action{Type: Create, Target: dir})
			continue
		}
		status, err := p.inspectDir(dir)
		if err != nil {
			return nil, err
		}
		switch status {
		case dirMissing:
			dirActions = append(dirActions, Action{Type: Create, Target: dir})
		case dirOurs:
			p.migrating[dir] = true
			dirActions = append(dirActions, Action{Type: Migrate, Target: dir, Detail: "folded directory -> files"})
		case dirForeign:
			p.blocked[dir] = true
			dirActions = append(dirActions, Action{Type: Conflict, Target: dir, Detail: "directory is a symlink not managed by belay"})
		case dirFile:
			p.blocked[dir] = true
			dirActions = append(dirActions, Action{Type: Conflict, Target: dir, Detail: "path is not a directory"})
		}
	}

	targets := make([]string, 0, len(p.planned))
	for target := range p.planned {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	var linkActions []Action
	for _, target := range targets {
		link := p.planned[target]
		if !p.selected[link.pkg] {
			continue
		}
		if underAny(target, p.blocked) {
			continue
		}
		a, err := p.linkAction(link)
		if err != nil {
			return nil, err
		}
		if a != nil {
			switch a.Type {
			case Replace:
				p.replacing[a.Target] = true
			case Adopt:
				p.adopting[a.Target] = true
			}
			linkActions = append(linkActions, *a)
		}
	}
	sort.SliceStable(linkActions, func(i, j int) bool {
		ci, cj := linkActions[i].IsConflict(), linkActions[j].IsConflict()
		if ci != cj {
			return !ci
		}
		return linkActions[i].Target < linkActions[j].Target
	})

	actions := append(dirActions, linkActions...)
	if !p.noPrune {
		pruned, err := p.prune()
		if err != nil {
			return nil, err
		}
		actions = append(actions, pruned...)
	}
	return actions, nil
}

func (p *planner) linkAction(link linkEntry) (*Action, error) {
	if link.config {
		return p.configLinkAction(link)
	}
	target, source := link.target, link.source
	if p.underMigrating(target) {
		return &Action{Type: Create, Target: target, Source: source}, nil
	}
	info, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return &Action{Type: Create, Target: target, Source: source}, nil
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err := resolveLink(target)
		if err != nil {
			return nil, err
		}
		if !p.owns(resolved) {
			return &Action{Type: Conflict, Target: target, Detail: "symlink not managed by belay: " + resolved}, nil
		}
		if filepath.Clean(resolved) == filepath.Clean(source) {
			return nil, nil
		}
		return &Action{Type: Relink, Target: target, Source: source}, nil
	}
	if p.pending != nil && pathWithin(target, p.pending.Target) {
		return &Action{Type: Adopt, Target: target, Source: source, Detail: "move target into source"}, nil
	}
	if info.IsDir() {
		if link.isDir {
			ok, err := p.canReplace(target)
			if err != nil {
				return nil, err
			}
			if ok {
				return &Action{Type: Replace, Target: target, Source: source, Detail: "directory -> link"}, nil
			}
			if p.adopt {
				return &Action{Type: Adopt, Target: target, Source: source, Detail: "merge target contents into source"}, nil
			}
		}
		return &Action{Type: Conflict, Target: target, Detail: "target is a real directory; move it aside"}, nil
	}
	if p.adopt {
		return &Action{Type: Adopt, Target: target, Source: source, Detail: "move target into source"}, nil
	}
	return &Action{Type: Conflict, Target: target, Detail: "target exists and is not a symlink"}, nil
}

// configLinkAction plans one explicit config link. Unlike a package link, a
// foreign symlink at the target is relinked: the config is the source of truth.
// A real file or directory is still a conflict.
func (p *planner) configLinkAction(link linkEntry) (*Action, error) {
	target, source := link.target, link.source
	sourceInfo, err := p.l.fs.lstat(source)
	if err != nil {
		if os.IsNotExist(err) {
			return &Action{Type: Missing, Target: target, Source: source, Detail: "source missing: " + Abbrev(source, p.home)}, nil
		}
		return nil, err
	}
	if p.underMigrating(target) {
		return &Action{Type: Create, Target: target, Source: source}, nil
	}
	info, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return &Action{Type: Create, Target: target, Source: source}, nil
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err := resolveLink(target)
		if err != nil {
			return nil, err
		}
		if filepath.Clean(resolved) == filepath.Clean(source) {
			return nil, nil
		}
		return &Action{Type: Relink, Target: target, Source: source}, nil
	}
	if info.IsDir() {
		if p.adopt && sourceInfo.IsDir() {
			return &Action{Type: Adopt, Target: target, Source: source, Detail: "merge target contents into source"}, nil
		}
		return &Action{Type: Conflict, Target: target, Detail: "target is a real directory; move it aside"}, nil
	}
	if p.adopt && !sourceInfo.IsDir() {
		return &Action{Type: Adopt, Target: target, Source: source, Detail: "move target into source"}, nil
	}
	return &Action{Type: Conflict, Target: target, Detail: "target exists and is not a symlink"}, nil
}

// canReplace reports whether target contains only directories and managed
// links. Links at planned nodes must match; unplanned links can be pruned
// as part of the replacement, even when their destinations no longer exist.
func (p *planner) canReplace(target string) (bool, error) {
	ok := true
	err := filepath.WalkDir(target, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if path != target && d.Type()&os.ModeSymlink != 0 {
			resolved, err := resolveLink(path)
			if err != nil {
				return err
			}
			if p.owns(resolved) {
				n := p.l.nodes[path]
				if n == nil && !p.noPrune || n != nil && resolved == filepath.Clean(n.source) {
					return nil
				}
			}
		}
		ok = false
		return filepath.SkipAll
	})
	return ok && err == nil, err
}

func (p *planner) pruneRoots() []string {
	roots := map[string]bool{p.home: true}
	for target, n := range p.l.nodes {
		if !n.isDir || !p.l.real[target] || !pathWithin(target, p.home) {
			continue
		}
		for o := range n.pkgs {
			if p.selected[o] {
				roots[target] = true
				break
			}
		}
	}
	sorted := make([]string, 0, len(roots))
	for root := range roots {
		sorted = append(sorted, root)
	}
	sort.Strings(sorted)
	return sorted
}

func (p *planner) prune() ([]Action, error) {
	seen := map[string]bool{}
	var actions []Action
	dirs := directoryScan{home: p.home, checked: map[string]bool{}}
	for _, root := range p.pruneRoots() {
		if p.underMigrating(root) || underAny(root, p.replacing) || underAny(root, p.adopting) {
			continue
		}
		real, err := dirs.real(root)
		if err != nil {
			return nil, err
		}
		if !real {
			continue
		}
		entries, err := listDir(root)
		if err != nil {
			return nil, err
		}
		for _, d := range entries {
			if d.Type()&os.ModeSymlink == 0 {
				continue
			}
			path := filepath.Join(root, d.Name())
			if seen[path] {
				continue
			}
			if p.skipPrune[path] || underAny(path, p.replacing) || underAny(path, p.adopting) {
				continue
			}
			if _, planned := p.planned[path]; planned {
				continue
			}
			resolved, err := resolveLink(path)
			if err != nil {
				continue // vanished or unreadable: leave it
			}
			// Foreign links are never touched; only links into a repo are ours.
			if !p.owns(resolved) {
				continue
			}
			seen[path] = true
			actions = append(actions, Action{Type: Prune, Target: path})
		}
	}
	sort.Slice(actions, func(i, j int) bool { return actions[i].Target < actions[j].Target })
	return actions, nil
}

// owns reports whether path is inside any repo in the plan.
func (p *planner) owns(path string) bool {
	for _, root := range p.repos {
		if pathWithin(path, root) {
			return true
		}
	}
	return false
}

// pathWithin reports whether path is root or below it, lexically.
func pathWithin(path, root string) bool {
	path, root = filepath.Clean(path), filepath.Clean(root)
	if path == root {
		return true
	}
	return strings.HasPrefix(path, root+string(filepath.Separator))
}

func underAny(path string, set map[string]bool) bool {
	for root := range set {
		if pathWithin(path, root) {
			return true
		}
	}
	return false
}

// underMigrating reports whether path is inside a directory that will be
// replaced by a real directory this run.
func (p *planner) underMigrating(path string) bool {
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		if p.migrating[d] {
			return true
		}
		if d == filepath.Dir(d) {
			return false
		}
	}
}

// resolveLink returns the lexically resolved target of a symlink without
// following any further links.
func resolveLink(path string) (string, error) {
	dest, err := os.Readlink(path)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(path), dest)
	}
	return filepath.Clean(dest), nil
}

// Abbrev replaces the home prefix with "~".
func Abbrev(path, home string) string {
	path, home = filepath.Clean(path), filepath.Clean(home)
	if path == home {
		return "~"
	}
	if strings.HasPrefix(path, home+string(filepath.Separator)) {
		return "~/" + strings.TrimPrefix(path, home+string(filepath.Separator))
	}
	return path
}

type dirStatus int

const (
	dirMissing dirStatus = iota
	dirReal
	dirOurs
	dirForeign
	dirFile
)

func (p *planner) inspectDir(path string) (dirStatus, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return dirMissing, nil
		}
		return 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err := resolveLink(path)
		if err != nil {
			return 0, err
		}
		if p.owns(resolved) {
			return dirOurs, nil
		}
		return dirForeign, nil
	}
	if info.IsDir() {
		return dirReal, nil
	}
	return dirFile, nil
}
