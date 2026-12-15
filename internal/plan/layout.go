// Package plan turns one or more dotfiles repos plus the current filesystem
// into an ordered list of actions: create, relink, migrate, replace, prune and
// conflict.
package plan

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/sfrieds3/belay/internal/manifest"
)

// Package is one deployable package directory.
type Package struct {
	Name  string
	Dir   string
	Group string // optional group name; "" is the default group
	Repo  int    // index into the plan's repo list
}

// owner identifies who contributed a target: a package, a group's links, or a
// repo's top-level links. The repo index keeps same-named packages in different
// repos distinct.
type owner struct {
	repo int
	name string
}

func (o owner) isConfig() bool {
	return o.name == defaultLinksOwner || strings.HasPrefix(o.name, "optional.")
}

// node is one deployed target path contributed by one or more packages.
type node struct {
	target string
	source string
	isDir  bool
	pkgs   map[owner]bool
	marker bool // a .belay-shared file sits in the source directory
	alt    bool // the source directory holds ## alternates
	config bool // contributed by a config link, not a package
}

// configLink is one explicit target -> source placement from the config.
type configLink struct {
	target string
	source string
	owner  owner // "links" or "optional.NAME" of one repo
}

// layout is the fully folded tree for every package of every repo, selected or
// not.
type layout struct {
	repos    []string
	cfgs     []*manifest.Config
	home     string
	pkgs     []Package
	groups   []map[string]bool // per repo
	nodes    map[string]*node
	children map[string][]string // parent target -> child targets
	real     map[string]bool
	links    map[string]linkEntry // every placement the full layout makes
	config   []configLink
	fs       *overlay // repo reads, with any pending move applied
	goos     string   // the machine alternates and when conditions match
	hostname string
}

type linkEntry struct {
	target string
	source string
	isDir  bool
	pkg    owner
	config bool
}

// Config link owners. They share the selection namespace with package names.
const defaultLinksOwner = "links"

func groupLinksOwner(group string) string { return "optional." + group }

// discover finds the packages of the repo: top-level non-hidden directories
// with at least one dot-* entry (excluding every optional group's directory),
// plus the same one level down inside each optional group's directory. A
// group directory need not exist.
func discover(fsys *overlay, repo string, groups map[string]manifest.Group) ([]Package, error) {
	groupNames := make([]string, 0, len(groups))
	groupDirs := map[string]bool{}
	for name := range groups {
		groupNames = append(groupNames, name)
	}
	sort.Strings(groupNames)
	for _, name := range groupNames {
		if err := manifest.ValidateGroupName(name); err != nil {
			return nil, err
		}
		groupDirs[filepath.Join(repo, groups[name].DirFor(name))] = true
	}
	var pkgs []Package
	names := map[string]string{}
	add := func(name, dir, group string) error {
		if (owner{name: name}).isConfig() {
			return fmt.Errorf("package %q is reserved for config links", name)
		}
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
		entries, err := fsys.readDir(parent)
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
			ok, err := hasDotEntry(fsys, dir)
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

// machineHostname is the hostname alternates and when conditions match. An
// unavailable hostname is empty and matches nothing.
func machineHostname() string {
	name, _ := os.Hostname()
	return name
}

func hasDotEntry(fsys *overlay, dir string) (bool, error) {
	entries, err := fsys.readDir(dir)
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

// altSuffix marks a machine-specific variant: dot-gitconfig##os.darwin.
const altSuffix = "##"

// alternate is one directory entry split into the name that deploys and an
// optional machine selector.
type alternate struct {
	file  string // the name on disk, selector included
	name  string // the name that deploys
	kind  string // "", "os" or "host"
	value string
	match bool
}

// priority ranks a matching variant: host beats os beats the plain name.
func (a alternate) priority() int {
	switch a.kind {
	case "host":
		return 2
	case "os":
		return 1
	}
	return 0
}

// parseAlternate splits a name at the first ## into a deploy name and a
// selector. A name without ## is plain and always deploys.
func parseAlternate(name, goos, hostname string) (alternate, error) {
	base, selector, ok := strings.Cut(name, altSuffix)
	if !ok {
		return alternate{file: name, name: name}, nil
	}
	if base == "" {
		return alternate{}, fmt.Errorf("no file name before %q", altSuffix)
	}
	if strings.Contains(selector, altSuffix) {
		return alternate{}, fmt.Errorf("more than one %q selector", altSuffix)
	}
	kind, value, ok := strings.Cut(selector, ".")
	if !ok || value == "" {
		return alternate{}, fmt.Errorf("want %sos.NAME or %shost.NAME, got %q", altSuffix, altSuffix, selector)
	}
	a := alternate{file: name, name: base, kind: kind, value: value}
	switch kind {
	case "os":
		a.match = value == goos
	case "host":
		a.match = value == hostname
	default:
		return alternate{}, fmt.Errorf("unknown selector %q (want os or host)", kind)
	}
	return a, nil
}

// selectAlternates keeps at most one variant per deploy name: host beats os
// beats the plain name, and a name whose variants all fail to match is dropped.
// The second result reports whether any alternate was present, which keeps its
// directory from being linked whole.
func selectAlternates(alts []alternate) ([]alternate, bool, error) {
	best := map[string]alternate{}
	var order []string
	any := false
	for _, a := range alts {
		if a.kind != "" {
			any = true
		}
		cur, seen := best[a.name]
		if !seen {
			order = append(order, a.name)
			best[a.name] = a
			continue
		}
		switch {
		case !a.match || cur.match && cur.priority() > a.priority():
			// keep cur
		case !cur.match || a.priority() > cur.priority():
			best[a.name] = a
		default:
			return nil, false, fmt.Errorf("alternates %s and %s both match this machine", cur.file, a.file)
		}
	}
	out := make([]alternate, 0, len(order))
	for _, name := range order {
		if a := best[name]; a.match || a.kind == "" {
			out = append(out, a)
		}
	}
	return out, any, nil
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

func (l *layout) register(target, source string, isDir bool, o owner) error {
	if prev, ok := l.nodes[target]; ok {
		if prev.isDir != isDir {
			return fmt.Errorf("target %s is both a file (%s) and a directory (%s)", Abbrev(target, l.home), prev.source, source)
		}
		if prev.config != o.isConfig() {
			return l.duplicateTarget(target, l.otherOwner(prev, o), o)
		}
		if !isDir && prev.source != source {
			return l.duplicateTarget(target, l.otherOwner(prev, o), o)
		}
		if isDir && prev.source != source && prev.pkgs[o] {
			return l.duplicateTarget(target, l.otherOwner(prev, o), o)
		}
		prev.pkgs[o] = true
	} else {
		l.nodes[target] = &node{target: target, source: source, isDir: isDir, pkgs: map[owner]bool{o: true}, config: o.isConfig()}
	}
	for d := filepath.Dir(target); pathWithin(d, l.home); d = filepath.Dir(d) {
		n, ok := l.nodes[d]
		if !ok {
			break
		}
		n.pkgs[o] = true
		if d == l.home {
			break
		}
	}
	return nil
}

func (l *layout) duplicateTarget(target string, a, b owner) error {
	return fmt.Errorf("duplicate target %s (from %s and %s)", Abbrev(target, l.home), l.ownerName(a), l.ownerName(b))
}

// ownerName renders an owner for error messages. Single-repo runs keep the bare
// name; multi-repo runs add the repo.
func (l *layout) ownerName(o owner) string {
	if len(l.repos) == 1 {
		return o.name
	}
	return o.name + " in " + Abbrev(l.repos[o.repo], l.home)
}

// otherOwner returns an owner of n that is not o, for error messages.
func (l *layout) otherOwner(n *node, o owner) owner {
	for other := range n.pkgs {
		if other != o {
			return other
		}
	}
	for other := range n.pkgs {
		return other
	}
	return o
}

func (l *layout) walk(ri int, pkg, source, target string) error {
	info, err := l.fs.lstat(source)
	if err != nil {
		return err
	}
	o := owner{repo: ri, name: pkg}
	if info.IsDir() {
		if err := l.register(target, source, true, o); err != nil {
			return err
		}
		if _, err := l.fs.lstat(filepath.Join(source, ".belay-shared")); err == nil {
			l.nodes[target].marker = true
		}
		return l.walkChildren(ri, pkg, source, target, nil)
	}
	if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("%s: unsupported file type", source)
	}
	return l.register(target, source, false, o)
}

// walkChildren deploys the entries of one source directory into target,
// resolving ## alternates to one variant per deploy name. filter, when set,
// keeps only the raw names it accepts.
func (l *layout) walkChildren(ri int, pkg, source, target string, filter func(string) bool) error {
	alts, err := l.readAlternates(ri, source, filter)
	if err != nil {
		return err
	}
	selected, alternates, err := selectAlternates(alts)
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	if alternates {
		if n, ok := l.nodes[target]; ok {
			n.alt = true
		}
	}
	for _, a := range selected {
		if err := l.walk(ri, pkg, filepath.Join(source, a.file), filepath.Join(target, mapName(a.name))); err != nil {
			return err
		}
	}
	return nil
}

// readAlternates parses and junk-filters one directory's entries. filter, when
// set, keeps only the raw names it accepts.
func (l *layout) readAlternates(ri int, source string, filter func(string) bool) ([]alternate, error) {
	entries, err := l.fs.readDir(source)
	if err != nil {
		return nil, err
	}
	alts := make([]alternate, 0, len(entries))
	for _, e := range entries {
		if filter != nil && !filter(e.Name()) {
			continue
		}
		a, err := parseAlternate(e.Name(), l.goos, l.hostname)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(source, e.Name()), err)
		}
		if skipped, err := junk(a.name, l.cfgs[ri].Skip); err != nil {
			return nil, err
		} else if skipped {
			continue
		}
		alts = append(alts, a)
	}
	return alts, nil
}

// resolveConfigLinks expands one repo's config link tables into absolute
// targets and sources. A ~ path is relative to the target home, and a source
// that is not ~-prefixed or absolute is relative to that repo.
func (l *layout) resolveConfigLinks(ri int, cfg *manifest.Config) ([]configLink, error) {
	var out []configLink
	add := func(name string, links map[string]string) {
		targets := make([]string, 0, len(links))
		for target := range links {
			targets = append(targets, target)
		}
		sort.Strings(targets)
		for _, target := range targets {
			resolvedTarget := expandConfigPath(target, l.home)
			resolvedSource := expandConfigPath(links[target], l.home)
			if !filepath.IsAbs(resolvedSource) {
				resolvedSource = filepath.Join(l.repos[ri], resolvedSource)
			}
			out = append(out, configLink{
				target: filepath.Clean(resolvedTarget),
				source: filepath.Clean(resolvedSource),
				owner:  owner{repo: ri, name: name},
			})
		}
	}
	add(defaultLinksOwner, cfg.Links)
	names := make([]string, 0, len(cfg.Optional))
	for name := range cfg.Optional {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		add(groupLinksOwner(name), cfg.Optional[name].Links)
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

// RepoSpec is one repo in a plan: its root, its merged config, and the
// selection requested for it.
type RepoSpec struct {
	Root   string
	Config *manifest.Config
	// With deploys the named optional groups ("all" is every group).
	With []string
	// Packages restricts the run to the named packages or optional groups.
	Packages []string
}

// buildLayout maps every package of every repo into home and folds the result
// across all of them.
func buildLayout(repos []RepoSpec, home string, fsys *overlay) (*layout, error) {
	l := &layout{
		fs:       fsys,
		home:     home,
		nodes:    map[string]*node{},
		children: map[string][]string{},
		real:     map[string]bool{home: true},
		goos:     runtime.GOOS,
		hostname: machineHostname(),
	}
	for ri, rs := range repos {
		cfg := rs.Config
		if cfg == nil {
			cfg = manifest.Default()
		}
		l.repos = append(l.repos, rs.Root)
		l.cfgs = append(l.cfgs, cfg)
		groups := make(map[string]bool, len(cfg.Optional))
		for name := range cfg.Optional {
			groups[name] = true
		}
		l.groups = append(l.groups, groups)
		pkgs, err := discover(fsys, rs.Root, cfg.Optional)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", Abbrev(rs.Root, home), err)
		}
		for i := range pkgs {
			pkgs[i].Repo = ri
		}
		l.pkgs = append(l.pkgs, pkgs...)
		for _, pkg := range pkgs {
			if err := l.walkChildren(ri, pkg.Name, pkg.Dir, home, func(name string) bool {
				return strings.HasPrefix(name, "dot-")
			}); err != nil {
				return nil, err
			}
		}
		config, err := l.resolveConfigLinks(ri, cfg)
		if err != nil {
			return nil, err
		}
		l.config = append(l.config, config...)
	}
	seen := map[string]owner{}
	for _, cl := range l.config {
		if prev, ok := seen[cl.target]; ok {
			return nil, l.duplicateTarget(cl.target, prev, cl.owner)
		}
		seen[cl.target] = cl.owner
	}
	for _, cl := range l.config {
		info, err := fsys.lstat(cl.source)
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
	if err := l.decideReal(); err != nil {
		return nil, err
	}
	l.place()
	return l, nil
}

// configLabel names a repo's config file for error messages.
func (l *layout) configLabel(ri int) string {
	return Abbrev(l.repos[ri], l.home) + "/" + manifest.RepoConfigRel
}

// decideReal applies the folding rules. Home is always real.
func (l *layout) decideReal() error {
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
	// Rule 3b: config shared entries. Entries are global across the run: a
	// package name may live in any repo, and a path may be planned by any.
	seenShared := map[string]bool{}
	for ri, cfg := range l.cfgs {
		for _, entry := range cfg.Shared {
			if seenShared[entry] {
				continue
			}
			seenShared[entry] = true
			switch {
			case entry == "~" || strings.HasPrefix(entry, "~/"):
				target := filepath.Join(l.home, strings.TrimPrefix(strings.TrimPrefix(entry, "~"), "/"))
				if target == l.home {
					continue // home is always real
				}
				if n, ok := l.nodes[target]; ok && n.isDir {
					l.real[target] = true
				} else {
					return fmt.Errorf("%s: shared entry %q matches no package or planned directory", l.configLabel(ri), entry)
				}
			default:
				found := false
				for target, n := range l.nodes {
					if !n.isDir {
						continue
					}
					for o := range n.pkgs {
						if !o.isConfig() && o.name == entry {
							l.real[target] = true
							found = true
						}
					}
				}
				if !found {
					return fmt.Errorf("%s: shared entry %q matches no package or planned directory", l.configLabel(ri), entry)
				}
			}
		}
	}
	// Rule 3c: a directory holding ## alternates is always real: a whole-
	// directory link would expose the variant names that did not win.
	for target, n := range l.nodes {
		if n.isDir && n.alt {
			l.real[target] = true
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

func solePkg(n *node) owner {
	for o := range n.pkgs {
		return o
	}
	return owner{}
}

// requiredDirs returns the real directories that must exist for the selected
// links, excluding home itself.
func (l *layout) requiredDirs(selected map[owner]bool) map[string]bool {
	dirs := map[string]bool{}
	for target, link := range l.links {
		if !selected[link.pkg] {
			continue
		}
		if link.config {
			// A missing source is reported, not deployed: it must not create
			// the target's parent directories.
			if _, err := l.fs.lstat(link.source); err != nil {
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

// findPackage returns the package with the given name in one repo.
func (l *layout) findPackage(ri int, name string) (Package, bool) {
	for _, p := range l.pkgs {
		if p.Repo == ri && p.Name == name {
			return p, true
		}
	}
	return Package{}, false
}

// selectGroup adds a group's packages and config links in one repo.
func (l *layout) selectGroup(ri int, group string, selected map[owner]bool) {
	for _, p := range l.pkgs {
		if p.Repo == ri && p.Group == group {
			selected[owner{repo: ri, name: p.Name}] = true
		}
	}
	selected[owner{repo: ri, name: groupLinksOwner(group)}] = true
}

// selectAutomaticGroups augments only repos using their default selection.
// The caller skips this step when the CLI provided positional names.
func (l *layout) selectAutomaticGroups(specs []RepoSpec, selected map[owner]bool) {
	for ri, spec := range specs {
		if len(spec.Packages) > 0 {
			continue
		}
		for name, group := range l.cfgs[ri].Optional {
			if group.When.Matches(l.goos, l.hostname) {
				l.selectGroup(ri, name, selected)
			}
		}
	}
}

// selectPackages resolves each repo's positional names and --with groups.
// Command-line names and groups are global: they apply to every repo and are
// an error only when no repo has them. A repo's own RepoSpec selections come
// from its profile and restrict only that repo; repos without them keep their
// defaults. Explicit names (packages or groups) replace the default selection;
// groups from --with and the profile's with list are additive either way.
func (l *layout) selectPackages(specs []RepoSpec, cliWith, cliNames []string) (map[owner]bool, error) {
	selected := map[owner]bool{}
	matchedNames := map[string]bool{}
	matchedGroups := map[string]bool{}
	var allNames, allGroups []string
	allNames = append(allNames, cliNames...)
	allGroups = append(allGroups, cliWith...)
	for _, spec := range specs {
		allNames = append(allNames, spec.Packages...)
		allGroups = append(allGroups, spec.With...)
	}

	for ri := range l.repos {
		repoNames := cliNames
		if len(repoNames) == 0 && ri < len(specs) {
			repoNames = specs[ri].Packages
		}
		if len(repoNames) > 0 {
			for _, name := range repoNames {
				if _, ok := l.findPackage(ri, name); ok {
					selected[owner{repo: ri, name: name}] = true
					matchedNames[name] = true
					continue
				}
				if l.groups[ri][name] {
					l.selectGroup(ri, name, selected)
					matchedNames[name] = true
				}
			}
		} else {
			for _, p := range l.pkgs {
				if p.Repo == ri && p.Group == "" {
					selected[owner{repo: ri, name: p.Name}] = true
				}
			}
			selected[owner{repo: ri, name: defaultLinksOwner}] = true
		}

		groups := cliWith
		if ri < len(specs) {
			groups = append(append([]string{}, specs[ri].With...), cliWith...)
		}
		for _, group := range groups {
			if group == manifest.AllGroups {
				for _, p := range l.pkgs {
					if p.Repo == ri && p.Group != "" {
						selected[owner{repo: ri, name: p.Name}] = true
					}
				}
				for name := range l.groups[ri] {
					selected[owner{repo: ri, name: groupLinksOwner(name)}] = true
				}
				matchedGroups[group] = true
				continue
			}
			if !l.groups[ri][group] {
				continue
			}
			l.selectGroup(ri, group, selected)
			matchedGroups[group] = true
		}
	}

	for _, name := range allNames {
		if !matchedNames[name] {
			return nil, fmt.Errorf("unknown package or optional group %q", name)
		}
	}
	for _, group := range allGroups {
		if !matchedGroups[group] {
			return nil, fmt.Errorf("unknown optional group %q", group)
		}
	}
	return selected, nil
}

// directoryScan checks ancestors first, so directory scans never cross a
// symlink beneath home. The requested home itself is the scan's trusted root.
type directoryScan struct {
	home    string
	checked map[string]bool
}

func (s directoryScan) real(dir string) (bool, error) {
	if real, seen := s.checked[dir]; seen {
		return real, nil
	}
	stat := os.Stat
	if parent := filepath.Dir(dir); dir != s.home && dir != parent {
		real, err := s.real(parent)
		if err != nil || !real {
			s.checked[dir] = false
			return false, err
		}
		stat = os.Lstat
	}
	info, err := stat(dir)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	real := err == nil && info.IsDir()
	s.checked[dir] = real
	return real, nil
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
