package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sfrieds3/belay/internal/apply"
	"github.com/sfrieds3/belay/internal/manifest"
	"github.com/sfrieds3/belay/internal/plan"
)

const addUsageText = `belay add moves one existing file or directory into a package and links it.

Usage:
  belay add [flags] PATH PACKAGE

PATH must be inside home and start with a dot entry (~/.foo, ~/.config/foo).
It moves to PACKAGE/dot-foo or PACKAGE/dot-config/foo, creating the package if
needed, and the package is then deployed (like belay PACKAGE, without pruning).
Nothing moves if that plan has a conflict.

Flags:
  -C, --dir DIR            repo to add to (default: the repo that has PACKAGE,
                           else the only repo of the run)
      --home DIR           target home (default: $HOME)
  -p, --profile NAME       active profile (default: the local config's profile)
      --local-config FILE  local config
      --no-local           skip the local config
  -n, --check              dry run: print the plan; exit 1 if anything would
                           change
  -q, --quiet              only print changes and errors
      --color WHEN         color output: auto, always, never (default auto)
`

// cmdAdd handles `belay add PATH PACKAGE`.
func cmdAdd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("belay add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, addUsageText) }
	var (
		dirs        stringList
		home        string
		profile     string
		localConfig string
		noLocal     bool
		check       bool
		quiet       bool
		color       string
	)
	fs.Var(&dirs, "C", "repo root")
	fs.Var(&dirs, "dir", "repo root")
	fs.StringVar(&home, "home", "", "target home")
	fs.StringVar(&profile, "p", "", "active profile")
	fs.StringVar(&profile, "profile", "", "active profile")
	fs.StringVar(&localConfig, "local-config", "", "local config file")
	fs.BoolVar(&noLocal, "no-local", false, "skip the local config")
	fs.BoolVar(&check, "n", false, "dry run")
	fs.BoolVar(&check, "check", false, "dry run")
	fs.BoolVar(&quiet, "q", false, "quiet")
	fs.BoolVar(&quiet, "quiet", false, "quiet")
	fs.StringVar(&color, "color", string(colorAuto), "color output: auto, always, never")
	if err := fs.Parse(interspersed(fs, args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	mode := colorMode(color)
	switch mode {
	case colorAuto, colorAlways, colorNever:
	default:
		fmt.Fprintf(stderr, "belay: invalid --color %q (want auto, always, or never)\n", color)
		return 2
	}
	out := newPainter(stdout, mode)
	errs := newPainter(stderr, mode)
	fail := func(msg string) int {
		fmt.Fprintln(stderr, errs.red("belay: "+msg))
		return 2
	}
	if fs.NArg() != 2 {
		fs.Usage()
		return 2
	}
	path, pkg := fs.Arg(0), fs.Arg(1)
	if err := checkPackageName(pkg); err != nil {
		return fail(err.Error())
	}

	var local *manifest.Config
	var err error
	if !noLocal {
		if local, err = manifest.LoadLocal(localConfigPath(localConfig)); err != nil {
			return fail(err.Error())
		}
	}
	active := profile
	if active == "" && local != nil {
		active = local.Profile
	}
	cfgHome := os.Getenv("HOME")
	if cfgHome != "" {
		if abs, err := filepath.Abs(cfgHome); err == nil {
			cfgHome = abs
		}
	}
	roots, err := repoRoots(dirs, local, active, cfgHome)
	if err != nil {
		return fail(err.Error())
	}
	if len(roots) > 1 && hasLinks(local) {
		return fail("local [links] must be scoped per repo with [projects] when running multiple repos")
	}
	runs, err := repoRuns(roots, local, active, cfgHome)
	if err != nil {
		return fail(err.Error())
	}
	if home == "" {
		home = os.Getenv("HOME")
	}
	if home == "" {
		return fail("--home is required when $HOME is unset")
	}
	if home, err = filepath.Abs(home); err != nil {
		return fail(err.Error())
	}
	target, err := addTarget(path, home)
	if err != nil {
		return fail(err.Error())
	}
	if err := checkAddable(target, home, roots); err != nil {
		return fail(err.Error())
	}
	pkgDir, err := packageDir(runs, pkg)
	if err != nil {
		return fail(err.Error())
	}
	rel, err := filepath.Rel(home, target)
	if err != nil {
		return fail(err.Error())
	}
	source := filepath.Join(pkgDir, dotRel(rel))
	if _, err := os.Lstat(source); err == nil {
		return fail(fmt.Sprintf("%s already exists in the repo; use belay --adopt to merge into it", source))
	} else if !os.IsNotExist(err) {
		return fail(err.Error())
	}

	specs := make([]plan.RepoSpec, len(runs))
	for i, r := range runs {
		specs[i] = plan.RepoSpec{Root: r.Root, Config: r.Config}
	}
	p, err := plan.Build(plan.Options{
		Repos:    specs,
		Home:     home,
		Packages: []string{pkg},
		NoPrune:  true,
		Pending:  &plan.Pending{Target: target, Source: source},
	})
	if err != nil {
		return fail(err.Error())
	}
	for _, a := range p.Actions {
		fmt.Fprintln(stdout, formatAction(a, home, out))
	}
	if p.HasConflicts() {
		for _, a := range p.Actions {
			if a.IsConflict() && strings.HasPrefix(target, a.Target+string(filepath.Separator)) {
				return fail(fmt.Sprintf("not adding %s: %s would become one link to the package; keep it real with shared = [\"%s\"] in the repo config", plan.Abbrev(target, home), plan.Abbrev(a.Target, home), plan.Abbrev(a.Target, home)))
			}
		}
		return fail(fmt.Sprintf("not adding %s: the plan for %s has conflicts; nothing was moved", plan.Abbrev(target, home), pkg))
	}
	if !adopts(p, target) {
		return fail(fmt.Sprintf("not adding %s: the plan does not link it", plan.Abbrev(target, home)))
	}
	if check {
		if !quiet {
			fmt.Fprintf(stdout, "%s\n", out.yellow(fmt.Sprintf("belay: would move %s to %s", plan.Abbrev(target, home), source)))
		}
		return 1
	}
	res := apply.Run(p.Actions, roots)
	for _, err := range res.Errors {
		fmt.Fprintln(stderr, errs.red("belay: "+err.Error()))
	}
	if !quiet {
		fmt.Fprintf(stdout, "belay: %s applied, %s conflicts, %s errors\n",
			out.count(res.Applied, sgrGreen), out.count(res.Conflicts, sgrRed), out.count(len(res.Errors), sgrRed))
	}
	if len(res.Errors) > 0 || res.Conflicts > 0 {
		return 2
	}
	return 0
}

// interspersed moves flags after the positional arguments to the front, so
// `belay add ~/.foo foo -n` works like `belay add -n ~/.foo foo`. Unlink
// also accepts flags on either side of the positional arguments.
func interspersed(fs *flag.FlagSet, args []string) []string {
	var flags, rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			rest = append(rest, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			continue
		}
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return append(append(flags, "--"), rest...)
}

// checkPackageName rejects names that cannot be a top-level package directory.
func checkPackageName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
		return fmt.Errorf("invalid package name %q", name)
	}
	if strings.HasPrefix(name, "dot-") {
		return fmt.Errorf("invalid package name %q: dot- names are deployed entries, not packages", name)
	}
	return nil
}

// addTarget resolves PATH (~/..., absolute, or relative to the current
// directory) to an absolute path below home.
func addTarget(path, home string) (string, error) {
	path = manifest.ExpandHome(path, home)
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if abs == home || !strings.HasPrefix(abs, home+string(filepath.Separator)) {
		return "", fmt.Errorf("%s is not inside home %s", abs, home)
	}
	rel := strings.TrimPrefix(abs, home+string(filepath.Separator))
	first := strings.SplitN(rel, string(filepath.Separator), 2)[0]
	if !strings.HasPrefix(first, ".") || first == "." || first == ".." {
		return "", fmt.Errorf("%s: only dot entries in home deploy from a package (use a [links] entry for others)", plan.Abbrev(abs, home))
	}
	return abs, nil
}

// checkAddable requires target to be a real file or directory reached without
// symlinks below home, that holds no belay links into the repos and no
// relative links out of itself (they would dangle after the move).
func checkAddable(target, home string, roots []string) error {
	short := plan.Abbrev(target, home)
	for d := filepath.Dir(target); d != home; d = filepath.Dir(d) {
		info, err := os.Lstat(d)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s: %s is a symlink; add a real path", short, plan.Abbrev(d, home))
		}
	}
	info, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink, not a real file or directory", short)
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s: unsupported file type", short)
		}
		return nil
	}
	return filepath.WalkDir(target, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path != target && strings.HasPrefix(d.Name(), "dot-") {
			return fmt.Errorf("%s holds %s, which would deploy as %s", short, plan.Abbrev(path, home), "."+strings.TrimPrefix(d.Name(), "dot-"))
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		dest, err := os.Readlink(path)
		if err != nil {
			return err
		}
		relative := !filepath.IsAbs(dest)
		if relative {
			dest = filepath.Join(filepath.Dir(path), dest)
		}
		dest = filepath.Clean(dest)
		if relative && dest != target && !strings.HasPrefix(dest, target+string(filepath.Separator)) {
			return fmt.Errorf("%s holds a relative symlink out of it (%s) that would break once moved", short, plan.Abbrev(path, home))
		}
		for _, root := range roots {
			if dest == root || strings.HasPrefix(dest, root+string(filepath.Separator)) {
				return fmt.Errorf("%s holds a belay link (%s); run belay first", short, plan.Abbrev(path, home))
			}
		}
		return nil
	})
}

// packageDir finds the directory of pkg: the existing package in whichever
// repo has it, else a new top-level directory in the only repo of the run.
func packageDir(runs []repoRun, pkg string) (string, error) {
	var found []string
	for _, r := range runs {
		if _, ok := r.Config.Optional[pkg]; ok {
			return "", fmt.Errorf("%q is an optional group, not a package", pkg)
		}
		pkgs, err := plan.Discover(r.Root, r.Config)
		if err != nil {
			return "", err
		}
		for _, p := range pkgs {
			if p.Name == pkg {
				found = append(found, p.Dir)
			}
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return "", fmt.Errorf("package %q is in more than one repo; pick one with -C", pkg)
	case len(runs) == 1:
		return filepath.Join(runs[0].Root, pkg), nil
	default:
		return "", fmt.Errorf("package %q does not exist and the run has %d repos; pick one with -C", pkg, len(runs))
	}
}

// dotRel maps a home-relative path to its package-relative source: every
// leading-dot component becomes dot-.
func dotRel(rel string) string {
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		if strings.HasPrefix(part, ".") {
			parts[i] = "dot-" + part[1:]
		}
	}
	return filepath.Join(parts...)
}

// adopts reports whether the plan moves target, or entries below it, into the
// repo.
func adopts(p *plan.Plan, target string) bool {
	for _, a := range p.Actions {
		if a.Type == plan.Adopt && (a.Target == target || strings.HasPrefix(a.Target, target+string(filepath.Separator))) {
			return true
		}
	}
	return false
}
