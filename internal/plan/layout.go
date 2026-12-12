// Package plan turns a dotfiles repo plus the current filesystem into an
// ordered list of actions: create, relink, migrate, replace, prune and
// conflict.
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

// Package is one deployable package directory.
type Package struct {
	Name  string
	Dir   string
	Group string // optional group name; "" is the default group
}

// node is one deployed target path contributed by one or more packages.
type node struct {
	target string
	source string
	isDir  bool
	pkgs   map[string]bool
	marker bool // a .belay-shared file sits in the source directory
	config bool // contributed by a config link, not a package
}

// configLink is one explicit target -> source placement from the config.
type configLink struct {
	target string
	source string
	owner  string // "links" or "optional.NAME"
}

// layout is the fully folded tree for every package, selected or not.
type layout struct {
	repo     string
	home     string
	skip     []string
	pkgs     []Package
	groups   map[string]bool
	nodes    map[string]*node
	children map[string][]string // parent target -> child targets
	real     map[string]bool
	links    map[string]linkEntry // every placement the full layout makes
	config   []configLink
}

type linkEntry struct {
	target string
	source string
	isDir  bool
	pkg    string
	config bool
}

// Config link owners. They share the selection namespace with package names.
const defaultLinksOwner = "links"

func groupLinksOwner(group string) string { return "optional." + group }

func isConfigOwner(owner string) bool {
	return owner == defaultLinksOwner || strings.HasPrefix(owner, "optional.")
}

// discover finds the packages of the repo: top-level non-hidden directories
// with at least one dot-* entry (excluding every optional group's directory),
// plus the same one level down inside each optional group's directory. A
// group directory need not exist.
func discover(repo string, groups map[string]manifest.Group) ([]Package, error) {
	groupNames := make([]string, 0, len(groups))
	groupDirs := map[string]bool{}
	for name := range groups {
		groupNames = append(groupNames, name)
	}
	sort.Strings(groupNames)
	for _, name := range groupNames {
		groupDirs[filepath.Join(repo, groups[name].DirFor(name))] = true
	}
	var pkgs []Package
	names := map[string]string{}
	add := func(name, dir, group string) error {
		if _, ok := groups[name]; ok {
			return fmt.Errorf("package %q has the same name as an optional group", name)
		}
		if prev, ok := names[name]; ok {
			return fmt.Errorf("package %q is both %s and %s", name, prev, dir)
		}
		names[name] = dir
		pkgs = append(pkgs, Package{Name: name, Dir: dir, Group: group})
		return nil
	}
	scan := func(parent, group string) error {
		entries, err := os.ReadDir(parent)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			dir := filepath.Join(parent, e.Name())
			if group == "" && groupDirs[dir] {
				continue
			}
			ok, err := hasDotEntry(dir)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			if err := add(e.Name(), dir, group); err != nil {
				return err
			}
		}
		return nil
	}
	if err := scan(repo, ""); err != nil {
		return nil, err
	}
	for _, name := range groupNames {
		if err := scan(filepath.Join(repo, groups[name].DirFor(name)), name); err != nil {
			return nil, err
		}
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].Name < pkgs[j].Name })
	return pkgs, nil
}

func hasDotEntry(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "dot-") {
			return true, nil
		}
	}
	return false, nil
}

// mapName applies Stow --dotfiles renaming: dot-foo becomes .foo, anything
// else keeps its name.
func mapName(name string) string {
	if strings.HasPrefix(name, "dot-") {
		return "." + name[len("dot-"):]
	}
	return name
}

func junk(rel string, patterns []string) (bool, error) {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		switch part {
		case ".DS_Store", "__pycache__", ".belay-shared":
			return true, nil
		}
		if strings.HasSuffix(part, ".pyc") {
			return true, nil
		}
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

func (l *layout) register(target, source string, isDir bool, owner string) error {
	if prev, ok := l.nodes[target]; ok {
		if prev.isDir != isDir {
			return fmt.Errorf("target %s is both a file (%s) and a directory (%s)", Abbrev(target, l.home), prev.source, source)
		}
		if prev.config != isConfigOwner(owner) {
			return duplicateTarget(target, otherOwner(prev, owner), owner, l.home)
		}
		if !isDir && prev.source != source {
			return duplicateTarget(target, otherOwner(prev, owner), owner, l.home)
		}
		if isDir && prev.source != source && prev.pkgs[owner] {
			return duplicateTarget(target, otherOwner(prev, owner), owner, l.home)
		}
		prev.pkgs[owner] = true
	} else {
		l.nodes[target] = &node{target: target, source: source, isDir: isDir, pkgs: map[string]bool{owner: true}, config: isConfigOwner(owner)}
	}
	for d := filepath.Dir(target); pathWithin(d, l.home); d = filepath.Dir(d) {
		n, ok := l.nodes[d]
		if !ok {
			break
		}
		n.pkgs[owner] = true
		if d == l.home {
			break
		}
	}
	return nil
}

func duplicateTarget(target, a, b, home string) error {
	return fmt.Errorf("duplicate target %s (from %s and %s)", Abbrev(target, home), a, b)
}

// otherOwner returns an owner of n that is not owner, for error messages.
func otherOwner(n *node, owner string) string {
	for o := range n.pkgs {
		if o != owner {
			return o
		}
	}
	for o := range n.pkgs {
		return o
	}
	return "?"
}

func (l *layout) walk(pkg, source, target string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := l.register(target, source, true, pkg); err != nil {
			return err
		}
		if _, err := os.Lstat(filepath.Join(source, ".belay-shared")); err == nil {
			l.nodes[target].marker = true
		}
		entries, err := os.ReadDir(source)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if skipped, err := junk(e.Name(), l.skip); err != nil {
				return err
			} else if skipped {
				continue
			}
			if err := l.walk(pkg, filepath.Join(source, e.Name()), filepath.Join(target, mapName(e.Name()))); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("%s: unsupported file type", source)
	}
	return l.register(target, source, false, pkg)
}

// resolveConfigLinks expands the config link tables into absolute targets and
// sources. A ~ path is relative to the target home, and a source that is not
// ~-prefixed or absolute is relative to the repo.
func (l *layout) resolveConfigLinks(cfg *manifest.Config) ([]configLink, error) {
	var out []configLink
	add := func(owner string, links map[string]string) error {
		targets := make([]string, 0, len(links))
		for target := range links {
			targets = append(targets, target)
		}
		sort.Strings(targets)
		for _, target := range targets {
			resolvedTarget := expandConfigPath(target, l.home)
			resolvedSource := expandConfigPath(links[target], l.home)
			if !filepath.IsAbs(resolvedSource) {
				resolvedSource = filepath.Join(l.repo, resolvedSource)
			}
			out = append(out, configLink{
				target: filepath.Clean(resolvedTarget),
				source: filepath.Clean(resolvedSource),
				owner:  owner,
			})
		}
		return nil
	}
	if err := add(defaultLinksOwner, cfg.Links); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(cfg.Optional))
	for name := range cfg.Optional {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := add(groupLinksOwner(name), cfg.Optional[name].Links); err != nil {
			return nil, err
		}
	}
	seen := map[string]string{}
	for _, cl := range out {
		if prev, ok := seen[cl.target]; ok {
			return nil, duplicateTarget(cl.target, prev, cl.owner, l.home)
		}
		seen[cl.target] = cl.owner
	}
	return out, nil
}

// expandConfigPath replaces a leading ~ with home.
func expandConfigPath(path, home string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, strings.TrimPrefix(path, "~/"))
	}
	return path
}

// buildLayout maps every package into home and folds the result.
func buildLayout(repo, home string, cfg *manifest.Config) (*layout, error) {
	pkgs, err := discover(repo, cfg.Optional)
	if err != nil {
		return nil, err
	}
	groups := make(map[string]bool, len(cfg.Optional))
	for name := range cfg.Optional {
		groups[name] = true
	}
	l := &layout{
		repo:     repo,
		home:     home,
		skip:     cfg.Skip,
		pkgs:     pkgs,
		groups:   groups,
		nodes:    map[string]*node{},
		children: map[string][]string{},
		real:     map[string]bool{home: true},
	}
	for _, pkg := range pkgs {
		entries, err := os.ReadDir(pkg.Dir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "dot-") {
				continue
			}
			if err := l.walk(pkg.Name, filepath.Join(pkg.Dir, e.Name()), filepath.Join(home, mapName(e.Name()))); err != nil {
				return nil, err
			}
		}
	}
	config, err := l.resolveConfigLinks(cfg)
	if err != nil {
		return nil, err
	}
	l.config = config
	for _, cl := range config {
		info, err := os.Lstat(cl.source)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		isDir := err == nil && info.IsDir()
		if err := l.register(cl.target, cl.source, isDir, cl.owner); err != nil {
			return nil, err
		}
	}
	for target := range l.nodes {
		l.children[filepath.Dir(target)] = append(l.children[filepath.Dir(target)], target)
	}
	for parent := range l.children {
		sort.Strings(l.children[parent])
	}
	if err := l.decideReal(cfg); err != nil {
		return nil, err
	}
	l.place()
	return l, nil
}

// decideReal applies the folding rules. Home is always real.
func (l *layout) decideReal(cfg *manifest.Config) error {
	// Rule 2: two or more packages in or below a directory.
	for target, n := range l.nodes {
		if n.isDir && len(n.pkgs) >= 2 {
			l.real[target] = true
		}
	}
	// Rule 3a: .belay-shared markers.
	for target, n := range l.nodes {
		if n.isDir && n.marker {
			l.real[target] = true
		}
	}
	// Rule 3b: config shared entries.
	byName := map[string]bool{}
	for _, p := range l.pkgs {
		byName[p.Name] = true
	}
	for _, entry := range cfg.Shared {
		switch {
		case byName[entry]:
			for target, n := range l.nodes {
				if n.isDir && n.pkgs[entry] {
					l.real[target] = true
				}
			}
		case entry == "~" || strings.HasPrefix(entry, "~/"):
			target := filepath.Join(l.home, strings.TrimPrefix(strings.TrimPrefix(entry, "~"), "/"))
			if target == l.home {
				continue // home is always real
			}
			if n, ok := l.nodes[target]; ok && n.isDir {
				l.real[target] = true
			} else {
				return fmt.Errorf("belay.toml: shared entry %q matches no package or planned directory", entry)
			}
		default:
			return fmt.Errorf("belay.toml: shared entry %q matches no package or planned directory", entry)
		}
	}
	// dot- renaming at depth: a whole-directory link would expose the dot-
	// name, so every ancestor is real. Junk does not force a real directory:
	// it is ignored state, harmless inside a whole-directory link.
	for target, n := range l.nodes {
		if filepath.Base(target) == filepath.Base(n.source) {
			continue
		}
		for d := filepath.Dir(target); pathWithin(d, l.home); d = filepath.Dir(d) {
			l.real[d] = true
			if d == l.home {
				break
			}
		}
	}
	// Config links force every ancestor of their target real, so a link is
	// never buried inside a whole-directory package link. All groups count,
	// selected or not.
	for _, cl := range l.config {
		for d := filepath.Dir(cl.target); pathWithin(d, l.home); d = filepath.Dir(d) {
			l.real[d] = true
			if d == l.home {
				break
			}
		}
	}
	// Rule 4: every ancestor of a real directory is real.
	targets := make([]string, 0, len(l.real))
	for target := range l.real {
		targets = append(targets, target)
	}
	for _, target := range targets {
		for d := filepath.Dir(target); pathWithin(d, l.home); d = filepath.Dir(d) {
			l.real[d] = true
			if d == l.home {
				break
			}
		}
	}
	return nil
}

// place records every link the folded layout makes: whole directories at their
// highest non-real level and files whose parent is real.
func (l *layout) place() {
	l.links = map[string]linkEntry{}
	var walk func(parent string)
	walk = func(parent string) {
		for _, target := range l.children[parent] {
			n := l.nodes[target]
			if n.isDir {
				if l.real[target] {
					walk(target)
					continue
				}
				l.links[target] = linkEntry{target: target, source: n.source, isDir: true, pkg: solePkg(n)}
				continue
			}
			l.links[target] = linkEntry{target: target, source: n.source, isDir: false, pkg: solePkg(n)}
		}
	}
	walk(l.home)
	// Config links are placements of their own; the walk above may not reach
	// them when their ancestors are real but hold no package entries.
	for _, cl := range l.config {
		l.links[cl.target] = linkEntry{target: cl.target, source: cl.source, pkg: cl.owner, config: true}
	}
}

func solePkg(n *node) string {
	for name := range n.pkgs {
		return name
	}
	return ""
}

// requiredDirs returns the real directories that must exist for the selected
// links, excluding home itself.
func (l *layout) requiredDirs(selected map[string]bool) map[string]bool {
	dirs := map[string]bool{}
	for target, link := range l.links {
		if !selected[link.pkg] {
			continue
		}
		if link.config {
			// A missing source is reported, not deployed: it must not create
			// the target's parent directories.
			if _, err := os.Lstat(link.source); err != nil {
				continue
			}
		}
		for d := filepath.Dir(target); pathWithin(d, l.home) && d != l.home; d = filepath.Dir(d) {
			if l.real[d] {
				dirs[d] = true
			}
		}
	}
	return dirs
}

// package returns the package with the given name.
func (l *layout) findPackage(name string) (Package, bool) {
	for _, p := range l.pkgs {
		if p.Name == name {
			return p, true
		}
	}
	return Package{}, false
}

// groupPackages adds every package of a group to selected.
func (l *layout) groupPackages(group string, selected map[string]bool) {
	for _, p := range l.pkgs {
		if p.Group == group {
			selected[p.Name] = true
		}
	}
}

// selectPackages resolves the positional names and the --with groups.
// Positional names (packages or groups) restrict the run to exactly those;
// otherwise the default group plus every --with group deploys.
func (l *layout) selectPackages(names, with []string) (map[string]bool, error) {
	selected := map[string]bool{}
	if len(names) > 0 {
		for _, name := range names {
			if _, ok := l.findPackage(name); ok {
				selected[name] = true
				continue
			}
			if l.groups[name] {
				l.groupPackages(name, selected)
				selected[groupLinksOwner(name)] = true
				continue
			}
			return nil, fmt.Errorf("unknown package or optional group %q", name)
		}
		return selected, nil
	}
	for _, p := range l.pkgs {
		if p.Group == "" {
			selected[p.Name] = true
		}
	}
	selected[defaultLinksOwner] = true
	for _, group := range with {
		if group == "all" {
			for _, p := range l.pkgs {
				if p.Group != "" {
					selected[p.Name] = true
				}
			}
			for name := range l.groups {
				selected[groupLinksOwner(name)] = true
			}
			continue
		}
		if !l.groups[group] {
			return nil, fmt.Errorf("unknown optional group %q", group)
		}
		l.groupPackages(group, selected)
		selected[groupLinksOwner(group)] = true
	}
	return selected, nil
}

// isRealDir reports whether target is a real directory on disk (not a symlink).
func isRealDir(target string) bool {
	info, err := os.Lstat(target)
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}

// listDir returns the direct entries of a real directory.
func listDir(dir string) ([]fs.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return entries, nil
}
