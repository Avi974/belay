// Command belay links dotfiles repos into place, deriving the layout from each
// repo's package folders.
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

// version is set at release time with -X main.version.
var version = "dev"

const usageText = `belay links dotfiles repos into place.

Each top-level directory with a dot-* entry is a package; dot-* entries deploy
into home with dot- renamed to . at every depth. Directories shared by two or
more packages become real directories, everything else is linked whole.
Optional groups (config [optional.NAME]) hold packages one level down and
deploy when explicitly selected or when 'when' matches the OS or hostname.
Repo config lives in .belay/config.toml; the local config can add repos,
scope overrides per repo, and pick a profile.

Usage:
  belay [flags] [PACKAGE|GROUP...]
  belay status [flags] [PACKAGE|GROUP...]
  belay unlink [flags] PACKAGE|GROUP...
  belay add [flags] PATH PACKAGE
  belay completion (zsh|bash|fish)

Flags:
  -C, --dir DIR            repo root to run (repeatable; default: the repos in
                           the local config, else the .belay/config.toml or git
                           root found by walking up)
      --home DIR           target home (default: $HOME)
  -w, --with GROUP         deploy an optional group (repeatable; all = every
                           group)
  -p, --profile NAME       active profile (default: the local config's profile)
      --local-config FILE  local config (default:
                           $XDG_CONFIG_HOME/belay/config.toml)
      --no-local           skip the local config
  -n, --check              dry run: print the plan; exit 1 if anything would
                           change
      --no-prune           do not remove stale links
      --adopt              adopt existing real files and directories into the
                           repo instead of conflicting
  -q, --quiet              only print changes and errors
      --json               print the deploy or unlink plan/result as JSON
      --names              print package and group names (for completion)
      --color WHEN         color output: auto, always, never (default auto)
      --version            print the version

Positional names or profile packages replace the default selection.
Groups from --with or a profile's with list are added to that selection.
Status reports installed links and deployment issues without changing files.
Unlink removes links for explicitly named packages or groups. The profile can
scope repos but does not select packages or groups. Unlink does not accept
--with, --adopt, or --no-prune; use -n to preview removals.
Add moves one file or directory from home into a package (dot- renamed) and
links it; see belay add --help.

Exit codes: 0 ok, 1 changes pending (--check) or drift/broken links (status),
2 conflicts or errors.
`

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	// Handle subcommands before flag parsing.
	if len(args) > 0 && args[0] == "completion" {
		if err := cmdCompletion(args[1:], stdout); err != nil {
			fmt.Fprintf(stderr, "belay: %v\n", err)
			return 2
		}
		return 0
	}
	if len(args) > 0 && args[0] == "add" {
		return cmdAdd(args[1:], stdout, stderr)
	}

	var command string
	if len(args) > 0 && (args[0] == "status" || args[0] == "unlink") {
		command, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("belay", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }

	var (
		dirs        stringList
		home        string
		with        stringList
		profile     string
		localConfig string
		noLocal     bool
		check       bool
		noPrune     bool
		adopt       bool
		quiet       bool
		jsonOutput  bool
		namesOnly   bool
		showVer     bool
		color       string
	)
	fs.Var(&dirs, "C", "repo root")
	fs.Var(&dirs, "dir", "repo root")
	fs.StringVar(&home, "home", "", "target home")
	if command != "unlink" {
		fs.Var(&with, "w", "deploy an optional group")
		fs.Var(&with, "with", "deploy an optional group")
		fs.BoolVar(&noPrune, "no-prune", false, "skip pruning")
		fs.BoolVar(&adopt, "adopt", false, "adopt existing targets into the repo")
	}
	fs.StringVar(&profile, "p", "", "active profile")
	fs.StringVar(&profile, "profile", "", "active profile")
	fs.StringVar(&localConfig, "local-config", "", "local config file")
	fs.BoolVar(&noLocal, "no-local", false, "skip the local config")
	fs.BoolVar(&check, "n", false, "dry run")
	fs.BoolVar(&check, "check", false, "dry run")
	fs.BoolVar(&quiet, "q", false, "quiet")
	fs.BoolVar(&quiet, "quiet", false, "quiet")
	fs.BoolVar(&jsonOutput, "json", false, "print the deploy or unlink plan/result as JSON")
	fs.BoolVar(&namesOnly, "names", false, "print package and group names")
	fs.StringVar(&color, "color", string(colorAuto), "color output: auto, always, never")
	fs.BoolVar(&showVer, "version", false, "print version")

	if command == "unlink" {
		args = interspersed(fs, args)
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if jsonOutput && (command == "status" || namesOnly || showVer) {
		fmt.Fprintln(stderr, "belay: --json is only for deploy or unlink, not status, --names, or --version")
		return 2
	}
	if showVer {
		fmt.Fprintf(stdout, "belay %s\n", version)
		return 0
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
	fail := func(msg string) { fmt.Fprintln(stderr, errs.red("belay: "+msg)) }
	if command == "unlink" && !namesOnly && fs.NArg() == 0 {
		fail("unlink requires at least one package or optional group")
		return 2
	}

	var local *manifest.Config
	var err error
	if !noLocal {
		if local, err = manifest.LoadLocal(localConfigPath(localConfig)); err != nil {
			fail(err.Error())
			return 2
		}
	}
	active := profile
	if active == "" && local != nil {
		active = local.Profile
	}
	// Config paths (~ in repos/projects) always mean the user's home, never
	// the deployment --home.
	cfgHome := os.Getenv("HOME")
	if cfgHome != "" {
		if abs, err := filepath.Abs(cfgHome); err == nil {
			cfgHome = abs
		}
	}
	roots, err := repoRoots(dirs, local, active, cfgHome)
	if err != nil {
		fail(err.Error())
		return 2
	}
	if len(roots) > 1 && hasLinks(local) {
		fail("local [links] must be scoped per repo with [projects] when running multiple repos")
		return 2
	}
	runs, err := repoRuns(roots, local, active, cfgHome)
	if err != nil {
		fail(err.Error())
		return 2
	}
	if active != "" && !profileDefined(active, local, runs) {
		fail(fmt.Sprintf("unknown profile %q", active))
		return 2
	}
	if namesOnly {
		list, err := names(runs)
		if err != nil {
			fail(err.Error())
			return 2
		}
		for _, name := range list {
			fmt.Fprintln(stdout, name)
		}
		return 0
	}
	if home == "" {
		home = os.Getenv("HOME")
	}
	if home == "" {
		fail("--home is required when $HOME is unset")
		return 2
	}
	home, err = filepath.Abs(home)
	if err != nil {
		fail(err.Error())
		return 2
	}
	specs := make([]plan.RepoSpec, len(runs))
	for i, r := range runs {
		specs[i] = plan.RepoSpec{Root: r.Root, Config: r.Config, With: r.With, Packages: r.Packages}
	}
	opts := plan.Options{Repos: specs, Home: home, With: with, Packages: fs.Args(), NoPrune: noPrune, Adopt: adopt}
	build := plan.Build
	switch command {
	case "status":
		return runStatus(stdout, out, fail, opts, quiet)
	case "unlink":
		build = plan.Unlink
	}
	p, err := build(opts)
	if err != nil {
		fail(err.Error())
		return 2
	}
	if jsonOutput {
		return deployJSON(stdout, fail, roots, p, check)
	}
	return deploy(stdout, stderr, out, errs, home, roots, p, check, quiet)
}

func deploy(stdout, stderr io.Writer, out, errs painter, home string, roots []string, p *plan.Plan, check, quiet bool) int {
	for _, a := range p.Actions {
		fmt.Fprintln(stdout, formatAction(a, home, out))
	}

	if check {
		switch {
		case p.HasConflicts():
			if !quiet {
				fmt.Fprintf(stdout, "belay: %s conflicts\n", out.count(conflictCount(p.Actions), sgrRed))
			}
			return 2
		case p.HasChanges():
			if !quiet {
				fmt.Fprintln(stdout, out.yellow("belay: changes pending"))
			}
			return 1
		default:
			if !quiet {
				fmt.Fprintln(stdout, out.green("belay: in sync"))
			}
			return 0
		}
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

// conflictCount reports how many planned actions cannot be applied because the
// target already holds different content. A check reports it the way it reports
// pending changes and a clean run, so every outcome ends with a summary line.
func conflictCount(actions []plan.Action) int {
	n := 0
	for _, a := range actions {
		if a.IsConflict() {
			n++
		}
	}
	return n
}

// localConfigPath returns the local config file: the flag, else
// $XDG_CONFIG_HOME/belay/config.toml, else $HOME/.config/belay/config.toml.
// XDG is honored on every platform.
func localConfigPath(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "belay", "config.toml")
	}
	return filepath.Join(os.Getenv("HOME"), ".config", "belay", "config.toml")
}

// resolve finds the repo root: the flag, else the nearest .belay/config.toml
// walking up, else the local config repo key, else the git toplevel, else the
// current directory.
func resolve(dir string, local *manifest.Config) (string, error) {
	if dir != "" {
		return filepath.Abs(dir)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if found := walkUp(cwd, func(d string) bool { return exists(filepath.Join(d, manifest.RepoConfigRel)) }); found != "" {
		return found, nil
	}
	if local != nil && local.Repo != "" {
		return filepath.Abs(manifest.ExpandHome(local.Repo, ""))
	}
	if found := walkUp(cwd, func(d string) bool { return exists(filepath.Join(d, ".git")) }); found != "" {
		return found, nil
	}
	return cwd, nil
}

func walkUp(dir string, match func(string) bool) string {
	for d := dir; ; d = filepath.Dir(d) {
		if match(d) {
			return d
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func formatAction(a plan.Action, home string, p painter) string {
	target := plan.Abbrev(a.Target, home)
	var symbol string
	switch a.Type {
	case plan.Create:
		symbol = "+"
	case plan.Relink, plan.Migrate, plan.Replace:
		symbol = "~"
	case plan.Adopt:
		symbol = ">"
	case plan.Prune, plan.UnlinkLink, plan.RemoveDir:
		symbol = "-"
	case plan.Conflict:
		symbol = "!"
	case plan.Missing:
		symbol = "?"
	default:
		symbol = string(a.Type)
	}
	line := p.marker(symbol) + " " + target
	if a.Detail != "" {
		line += " " + p.dim("("+a.Detail+")")
	}
	return line
}
