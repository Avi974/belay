// Package plan turns a manifest plus the current filesystem into an ordered
// list of actions: create, relink, migrate, prune and conflict.
package plan

import (
	"fmt"
	"io/fs"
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
	// Migrate replaces one of our directory symlinks (old folded layout) with a real directory.
	Migrate ActionType = "migrate"
	// Prune removes one of our symlinks that is dangling or no longer planned.
	Prune ActionType = "prune"
	// Conflict is a path belay refuses to touch.
	Conflict ActionType = "conflict"
)

// Action is one planned filesystem change.
type Action struct {
	Type   ActionType
	Target string
	Source string
	Detail string
}

// Changed reports whether applying the action modifies the filesystem.
func (a Action) Changed() bool {
	switch a.Type {
	case Create, Relink, Migrate, Prune:
		return true
	}
	return false
}

// IsConflict reports whether the action is a refusal.
func (a Action) IsConflict() bool { return a.Type == Conflict }

// Options controls plan construction.
type Options struct {
	RepoRoot string
	Home     string
	Profiles []string
	Only     []string
	NoPrune  bool
}

// Plan is an ordered set of actions.
type Plan struct {
	Actions []Action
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

type entryKind int

const (
	linkEntry entryKind = iota
	filesEntry
)

type entry struct {
	kind   entryKind
	group  string
	target string
	source string
	skip   []string
}

type filesTree struct {
	entry
	files []string // absolute target paths of files to link
}

// Build computes the plan for the selected groups and profiles.
func Build(m *manifest.Manifest, opts Options) (*Plan, error) {
	repo, err := filepath.Abs(opts.RepoRoot)
	if err != nil {
		return nil, err
	}
	home := opts.Home
	if home == "" {
		home = os.Getenv("HOME")
	}
	home, err = filepath.Abs(home)
	if err != nil {
		return nil, err
	}

	groups, err := selectGroups(m, opts.Profiles, opts.Only)
	if err != nil {
		return nil, err
	}

	p := &planner{
		repo:      repo,
		home:      home,
		manifest:  m,
		planned:   map[string]string{},
		claims:    map[string]bool{},
		migrating: map[string]bool{},
	}
	if err := p.collect(groups); err != nil {
		return nil, err
	}
	actions, err := p.actions(opts.NoPrune)
	if err != nil {
		return nil, err
	}
	return &Plan{Actions: actions}, nil
}

// selectGroups merges the default groups with requested profiles and applies --only.
func selectGroups(m *manifest.Manifest, profiles, only []string) (map[string]manifest.Group, error) {
	groups := make(map[string]manifest.Group, len(m.Groups))
	for name, g := range m.Groups {
		groups[name] = mergeGroup(manifest.Group{}, g)
	}
	for _, name := range profiles {
		prof, ok := m.Profiles[name]
		if !ok {
			return nil, fmt.Errorf("unknown profile %q", name)
		}
		for gname, g := range prof.Groups {
			groups[gname] = mergeGroup(groups[gname], g)
		}
	}
	if len(only) > 0 {
		filtered := make(map[string]manifest.Group, len(only))
		for _, name := range only {
			g, ok := groups[name]
			if !ok {
				return nil, fmt.Errorf("unknown group %q", name)
			}
			filtered[name] = g
		}
		groups = filtered
	}
	return groups, nil
}

func mergeGroup(dst, src manifest.Group) manifest.Group {
	if dst.Link == nil {
		dst.Link = map[string]string{}
	}
	if dst.Files == nil {
		dst.Files = map[string]string{}
	}
	for t, s := range src.Link {
		dst.Link[t] = s
	}
	for t, s := range src.Files {
		dst.Files[t] = s
	}
	dst.Skip = append(dst.Skip, src.Skip...)
	return dst
}

type planner struct {
	repo     string
	home     string
	manifest *manifest.Manifest

	entries   []entry
	trees     []*filesTree
	planned   map[string]string // target -> source it should point at
	claims    map[string]bool   // explicit link targets
	migrating map[string]bool   // directories that will replace our folded symlinks
}

func (p *planner) collect(groups map[string]manifest.Group) error {
	names := sortedGroupNames(groups)

	explicit := map[string]string{}
	for _, name := range names {
		g := groups[name]
		skip := append(append([]string{}, p.manifest.Skip...), g.Skip...)
		for _, target := range sortedKeys(g.Link) {
			absTarget := p.expand(target)
			absSource, err := p.source(g.Link[target])
			if err != nil {
				return fmt.Errorf("group %q link %s: %w", name, target, err)
			}
			if prev, ok := explicit[absTarget]; ok {
				return fmt.Errorf("duplicate target %s (from %s and group %q)", Abbrev(absTarget, p.home), prev, name)
			}
			explicit[absTarget] = "group " + name
			p.claims[absTarget] = true
			p.entries = append(p.entries, entry{kind: linkEntry, group: name, target: absTarget, source: absSource, skip: skip})
		}
		for _, target := range sortedKeys(g.Files) {
			absTarget := p.expand(target)
			absSource, err := p.source(g.Files[target])
			if err != nil {
				return fmt.Errorf("group %q files %s: %w", name, target, err)
			}
			info, err := os.Lstat(absSource)
			if err != nil {
				return fmt.Errorf("group %q files %s: source %s: %w", name, target, g.Files[target], err)
			}
			if !info.IsDir() {
				return fmt.Errorf("group %q files %s: source %s is not a directory", name, target, g.Files[target])
			}
			if prev, ok := explicit[absTarget]; ok {
				return fmt.Errorf("duplicate target %s (from %s and group %q)", Abbrev(absTarget, p.home), prev, name)
			}
			explicit[absTarget] = "group " + name
			p.entries = append(p.entries, entry{kind: filesEntry, group: name, target: absTarget, source: absSource, skip: skip})
		}
	}

	// A files target may not live inside a link target: the link would redirect
	// writes into the repo.
	for _, e := range p.entries {
		if e.kind != filesEntry {
			continue
		}
		for claim := range p.claims {
			if pathWithin(e.target, claim) {
				return fmt.Errorf("files target %s is inside link target %s", Abbrev(e.target, p.home), Abbrev(claim, p.home))
			}
		}
	}

	// Expand files trees. Link targets inside a files tree are carved out.
	expanded := map[string]string{}
	for _, e := range p.entries {
		if e.kind != filesEntry {
			continue
		}
		tree := &filesTree{entry: e}
		err := filepath.WalkDir(e.source, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(e.source, path)
			if err != nil {
				return err
			}
			if rel == "." {
				return nil
			}
			skipped, err := skipPath(rel, e.skip)
			if err != nil {
				return err
			}
			if skipped {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			target := filepath.Join(e.target, rel)
			if p.claimed(target) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if prev, ok := expanded[target]; ok {
				return fmt.Errorf("duplicate target %s (from %s and %s)", Abbrev(target, p.home), prev, e.source)
			}
			expanded[target] = e.source
			tree.files = append(tree.files, target)
			p.planned[target] = path
			return nil
		})
		if err != nil {
			return fmt.Errorf("group %q files %s: %w", e.group, Abbrev(e.target, p.home), err)
		}
		p.trees = append(p.trees, tree)
	}
	for claim := range p.claims {
		p.planned[claim] = ""
	}
	return nil
}

// claimed reports whether target is a link target or below one.
func (p *planner) claimed(target string) bool {
	if p.claims[target] {
		return true
	}
	for claim := range p.claims {
		if pathWithin(target, claim) {
			return true
		}
	}
	return false
}

func skipPath(rel string, patterns []string) (bool, error) {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		for _, pattern := range patterns {
			ok, err := filepath.Match(pattern, part)
			if err != nil {
				return false, fmt.Errorf("invalid skip pattern %q: %w", pattern, err)
			}
			if ok {
				return true, nil
			}
		}
	}
	return false, nil
}

func (p *planner) expand(target string) string {
	if target == "~" {
		return p.home
	}
	if strings.HasPrefix(target, "~/") {
		return filepath.Join(p.home, target[2:])
	}
	if filepath.IsAbs(target) {
		return filepath.Clean(target)
	}
	return filepath.Join(p.home, target)
}

func (p *planner) source(src string) (string, error) {
	if filepath.IsAbs(src) {
		return "", fmt.Errorf("source %q must be repo-relative", src)
	}
	abs := filepath.Join(p.repo, src)
	if !pathWithin(abs, p.repo) {
		return "", fmt.Errorf("source %q escapes the repo", src)
	}
	if _, err := os.Lstat(abs); err != nil {
		return "", fmt.Errorf("missing source %q: %w", src, err)
	}
	return abs, nil
}

type dirAction struct {
	action Action
	depth  int
}

func (p *planner) actions(noPrune bool) ([]Action, error) {
	var dirs []dirAction
	var links []Action
	blocked := map[string]bool{}

	addDir := func(target string, typ ActionType) {
		if typ == Migrate {
			p.migrating[target] = true
		}
		dirs = append(dirs, dirAction{
			action: Action{Type: typ, Target: target},
			depth:  strings.Count(filepath.Clean(target), string(filepath.Separator)),
		})
	}

	type treeFile struct{ target, source string }
	var treeFiles []treeFile

	// Files trees: the root directory, then every intermediate directory, then links.
	for _, tree := range p.trees {
		status, err := p.inspectDir(tree.target)
		if err != nil {
			return nil, err
		}
		switch status {
		case dirMissing:
			addDir(tree.target, Create)
		case dirOurs:
			addDir(tree.target, Migrate)
		case dirForeign:
			links = append(links, Action{Type: Conflict, Target: tree.target, Detail: "files target is a symlink not managed by belay"})
			blocked[tree.target] = true
			continue
		case dirFile:
			links = append(links, Action{Type: Conflict, Target: tree.target, Detail: "files target is not a directory"})
			blocked[tree.target] = true
			continue
		}

		wanted := map[string]bool{}
		for _, f := range tree.files {
			for d := filepath.Dir(f); pathWithin(d, tree.target) && d != tree.target; d = filepath.Dir(d) {
				wanted[d] = true
			}
		}
		sortedDirs := make([]string, 0, len(wanted))
		for d := range wanted {
			sortedDirs = append(sortedDirs, d)
		}
		sort.Slice(sortedDirs, func(i, j int) bool {
			di := strings.Count(sortedDirs[i], string(filepath.Separator))
			dj := strings.Count(sortedDirs[j], string(filepath.Separator))
			if di != dj {
				return di < dj
			}
			return sortedDirs[i] < sortedDirs[j]
		})
		for _, d := range sortedDirs {
			if underAny(d, blocked) {
				continue
			}
			if p.underMigrating(d) {
				addDir(d, Create)
				continue
			}
			status, err := p.inspectDir(d)
			if err != nil {
				return nil, err
			}
			switch status {
			case dirMissing:
				addDir(d, Create)
			case dirOurs:
				addDir(d, Migrate)
			case dirForeign:
				links = append(links, Action{Type: Conflict, Target: d, Detail: "parent directory is a symlink not managed by belay"})
				blocked[d] = true
			case dirFile:
				links = append(links, Action{Type: Conflict, Target: d, Detail: "parent path is not a directory"})
				blocked[d] = true
			}
		}
		for _, f := range tree.files {
			if underAny(f, blocked) {
				continue
			}
			treeFiles = append(treeFiles, treeFile{target: f, source: p.planned[f]})
		}
	}

	sort.Slice(dirs, func(i, j int) bool {
		if dirs[i].depth != dirs[j].depth {
			return dirs[i].depth < dirs[j].depth
		}
		return dirs[i].action.Target < dirs[j].action.Target
	})
	var actions []Action
	for _, d := range dirs {
		actions = append(actions, d.action)
	}

	for _, e := range p.entries {
		if e.kind != linkEntry {
			continue
		}
		a, err := p.linkAction(e.target, e.source)
		if err != nil {
			return nil, err
		}
		if a != nil {
			links = append(links, *a)
		}
	}
	for _, tf := range treeFiles {
		a, err := p.linkAction(tf.target, tf.source)
		if err != nil {
			return nil, err
		}
		if a != nil {
			links = append(links, *a)
		}
	}
	sort.SliceStable(links, func(i, j int) bool {
		ci, cj := links[i].IsConflict(), links[j].IsConflict()
		if ci != cj {
			return !ci // real actions before conflicts
		}
		return links[i].Target < links[j].Target
	})
	actions = append(actions, links...)

	if !noPrune {
		pruned, err := p.prune()
		if err != nil {
			return nil, err
		}
		actions = append(actions, pruned...)
	}
	return actions, nil
}

func (p *planner) linkAction(target, source string) (*Action, error) {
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
	if info.Mode()&os.ModeSymlink == 0 {
		detail := "target exists and is not a symlink"
		if info.IsDir() {
			detail = "target is a real directory (old unfolded layout?); remove it manually"
		}
		return &Action{Type: Conflict, Target: target, Detail: detail}, nil
	}
	resolved, err := resolveLink(target)
	if err != nil {
		return nil, err
	}
	if !pathWithin(resolved, p.repo) {
		return &Action{Type: Conflict, Target: target, Detail: "symlink not managed by belay: " + resolved}, nil
	}
	if filepath.Clean(resolved) == filepath.Clean(source) {
		return nil, nil
	}
	return &Action{Type: Relink, Target: target, Source: source}, nil
}

func (p *planner) prune() ([]Action, error) {
	if len(p.entries) == 0 {
		return nil, nil
	}
	// Ownership is checked against every group the manifest could select, not
	// just the ones selected this run, so --only and profiles never prune links
	// another group would place.
	owned := p.manifestGroups()

	roots := map[string]bool{}
	recursive := map[string]bool{}
	for _, e := range p.entries {
		if e.kind == filesEntry {
			roots[e.target] = true
			recursive[e.target] = true
		} else {
			roots[filepath.Dir(e.target)] = true
		}
	}
	seen := map[string]bool{}
	var actions []Action
	add := func(path string) {
		if seen[path] {
			return
		}
		seen[path] = true
		actions = append(actions, Action{Type: Prune, Target: path})
	}
	for root := range roots {
		if recursive[root] {
			info, err := os.Lstat(root)
			if err != nil || !info.IsDir() {
				continue
			}
			err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if path == root || d.Type()&os.ModeSymlink == 0 {
					return nil
				}
				if p.prunable(path, owned) {
					add(path)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, d := range entries {
			path := filepath.Join(root, d.Name())
			if d.Type()&os.ModeSymlink == 0 {
				continue
			}
			if p.prunable(path, owned) {
				add(path)
			}
		}
	}
	sort.Slice(actions, func(i, j int) bool { return actions[i].Target < actions[j].Target })
	return actions, nil
}

func (p *planner) prunable(path string, owned []ownedGroup) bool {
	resolved, err := resolveLink(path)
	if err != nil {
		return false // vanished or unreadable: leave it
	}
	// Foreign links are never touched; only links pointing into the repo are ours.
	if !pathWithin(resolved, p.repo) {
		return false
	}
	if _, planned := p.planned[path]; planned {
		return false
	}
	return !p.ownedByManifest(path, resolved, owned)
}

// ownedGroup is one group as it could be selected, with the skip patterns that
// apply to its files trees.
type ownedGroup struct {
	group manifest.Group
	skip  []string
}

// manifestGroups returns every group definition the manifest could select,
// ignoring --only and --profiles: the default groups, then the default groups
// merged with each profile. Ownership checks consult all of them.
func (p *planner) manifestGroups() []ownedGroup {
	base := make(map[string]manifest.Group, len(p.manifest.Groups))
	for name, g := range p.manifest.Groups {
		base[name] = cloneGroup(g)
	}
	var out []ownedGroup
	add := func(groups map[string]manifest.Group) {
		for _, name := range sortedGroupNames(groups) {
			g := groups[name]
			skip := append(append([]string{}, p.manifest.Skip...), g.Skip...)
			out = append(out, ownedGroup{group: g, skip: skip})
		}
	}
	add(base)
	for _, prof := range p.manifest.Profiles {
		merged := make(map[string]manifest.Group, len(base)+len(prof.Groups))
		for name, g := range base {
			merged[name] = cloneGroup(g)
		}
		for name, g := range prof.Groups {
			merged[name] = mergeGroup(merged[name], g)
		}
		add(merged)
	}
	return out
}

// ownedByManifest reports whether some group, selected or not, would place a
// link at path pointing at resolved. It mirrors files-tree expansion without
// walking the source trees: a link is owned when it equals an expanded link
// target, or sits inside a files target with a destination that mirrors the
// source, exists, and is not skipped.
func (p *planner) ownedByManifest(path, resolved string, groups []ownedGroup) bool {
	for _, og := range groups {
		g := og.group
		for _, target := range sortedKeys(g.Link) {
			if p.expand(target) == path {
				return true
			}
		}
		for _, target := range sortedKeys(g.Files) {
			root := p.expand(target)
			if !pathWithin(path, root) {
				continue
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				continue
			}
			source := filepath.Join(p.repo, g.Files[target])
			if !pathWithin(source, p.repo) {
				continue
			}
			if rel == "." {
				// The files target itself: only ours when it points at the source.
				if resolved == source {
					return true
				}
				continue
			}
			if skipped, err := skipPath(rel, og.skip); err != nil || skipped {
				continue
			}
			want := filepath.Join(source, rel)
			if want != resolved {
				continue
			}
			if _, err := os.Lstat(want); err == nil {
				return true
			}
		}
	}
	return false
}

func cloneGroup(g manifest.Group) manifest.Group {
	out := manifest.Group{Skip: append([]string(nil), g.Skip...)}
	if g.Link != nil {
		out.Link = make(map[string]string, len(g.Link))
		for target, source := range g.Link {
			out.Link[target] = source
		}
	}
	if g.Files != nil {
		out.Files = make(map[string]string, len(g.Files))
		for target, source := range g.Files {
			out.Files[target] = source
		}
	}
	return out
}

func sortedGroupNames(groups map[string]manifest.Group) []string {
	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// pathWithin reports whether path is root or below it, lexically.
func pathWithin(path, root string) bool {
	path, root = filepath.Clean(path), filepath.Clean(root)
	if path == root {
		return true
	}
	return strings.HasPrefix(path, root+string(filepath.Separator))
}

// underMigrating reports whether path is strictly inside a directory that will
// be replaced by a real directory this run.
func (p *planner) underMigrating(path string) bool {
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		if p.migrating[d] {
			return true
		}
		if filepath.Dir(d) == d {
			return false
		}
	}
}

func underAny(path string, blocked map[string]bool) bool {
	for b := range blocked {
		if pathWithin(path, b) {
			return true
		}
	}
	return false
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
		if pathWithin(resolved, p.repo) {
			return dirOurs, nil
		}
		return dirForeign, nil
	}
	if info.IsDir() {
		return dirReal, nil
	}
	return dirFile, nil
}
