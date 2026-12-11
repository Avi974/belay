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

// Package is one deployable top-level package directory.
type Package struct {
	Name     string
	Dir      string
	Personal bool
}

// node is one deployed target path contributed by one or more packages.
type node struct {
	target string
	source string
	isDir  bool
	pkgs   map[string]bool
	marker bool // a .belay-shared file sits in the source directory
	junk   bool // an entry below is skipped, so this dir cannot be linked whole
}

// layout is the fully folded tree for every package, selected or not.
type layout struct {
	repo     string
	home     string
	skip     []string
	pkgs     []Package
	nodes    map[string]*node
	children map[string][]string // parent target -> child targets
	real     map[string]bool
	links    map[string]linkEntry // every placement the full layout makes
}

type linkEntry struct {
	target string
	source string
	isDir  bool
	pkg    string
}

// discover finds the packages of the repo: top-level non-hidden directories
// with at least one dot-* entry, plus the same one level down inside the
// personal directory.
func discover(repo, personal string) ([]Package, error) {
	entries, err := os.ReadDir(repo)
	if err != nil {
		return nil, err
	}
	personalDir := filepath.Join(repo, personal)
	var pkgs []Package
	names := map[string]string{}
	add := func(name, dir string, isPersonal bool) error {
		if prev, ok := names[name]; ok {
			return fmt.Errorf("package %q is both %s and %s", name, prev, dir)
		}
		names[name] = dir
		pkgs = append(pkgs, Package{Name: name, Dir: dir, Personal: isPersonal})
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(repo, e.Name())
		if dir == personalDir {
			continue
		}
		ok, err := hasDotEntry(dir)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if err := add(e.Name(), dir, false); err != nil {
			return nil, err
		}
	}
	personalEntries, err := os.ReadDir(personalDir)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		personalEntries = nil
	}
	for _, e := range personalEntries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(personalDir, e.Name())
		ok, err := hasDotEntry(dir)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if err := add(e.Name(), dir, true); err != nil {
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

func (l *layout) register(target, source string, isDir bool, pkg string) error {
	if prev, ok := l.nodes[target]; ok {
		if prev.isDir != isDir {
			return fmt.Errorf("target %s is both a file (%s) and a directory (%s)", Abbrev(target, l.home), prev.source, source)
		}
		if !isDir && prev.source != source {
			return fmt.Errorf("duplicate target %s (from %s and %s)", Abbrev(target, l.home), prev.source, source)
		}
		if isDir && prev.source != source && prev.pkgs[pkg] {
			return fmt.Errorf("duplicate target %s (from %s and %s)", Abbrev(target, l.home), prev.source, source)
		}
		prev.pkgs[pkg] = true
	} else {
		l.nodes[target] = &node{target: target, source: source, isDir: isDir, pkgs: map[string]bool{pkg: true}}
	}
	for d := filepath.Dir(target); pathWithin(d, l.home); d = filepath.Dir(d) {
		n, ok := l.nodes[d]
		if !ok {
			break
		}
		n.pkgs[pkg] = true
		if d == l.home {
			break
		}
	}
	return nil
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
				l.nodes[target].junk = true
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

// buildLayout maps every package into home and folds the result.
func buildLayout(repo, home string, cfg *manifest.Config) (*layout, error) {
	pkgs, err := discover(repo, cfg.Personal)
	if err != nil {
		return nil, err
	}
	l := &layout{
		repo:     repo,
		home:     home,
		skip:     cfg.Skip,
		pkgs:     pkgs,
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
	// dot- renaming at depth and skipped junk: a whole-directory link would
	// expose the dot- name or the junk, so every ancestor is real.
	for target, n := range l.nodes {
		if filepath.Base(target) == filepath.Base(n.source) && !n.junk {
			continue
		}
		if n.junk {
			l.real[target] = true
		}
		for d := filepath.Dir(target); pathWithin(d, l.home); d = filepath.Dir(d) {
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

// selectPackages resolves the positional names and the personal flag.
func (l *layout) selectPackages(names []string, personal bool) (map[string]bool, error) {
	selected := map[string]bool{}
	if len(names) > 0 {
		for _, name := range names {
			if _, ok := l.findPackage(name); !ok {
				return nil, fmt.Errorf("unknown package %q", name)
			}
			selected[name] = true
		}
	} else {
		for _, p := range l.pkgs {
			if !p.Personal {
				selected[p.Name] = true
			}
		}
	}
	if personal {
		for _, p := range l.pkgs {
			if p.Personal {
				selected[p.Name] = true
			}
		}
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
