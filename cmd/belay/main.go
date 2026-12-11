// Command belay links a dotfiles repo into place, deriving the layout from the
// repo's package folders.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/sfrieds3/belay/internal/apply"
	"github.com/sfrieds3/belay/internal/manifest"
	"github.com/sfrieds3/belay/internal/plan"
)

// version is set at release time with -X main.version.
var version = "dev"

const usageText = `belay links a dotfiles repo into place.

Each top-level directory with a dot-* entry is a package; dot-* entries deploy
into home with dot- renamed to . at every depth. Directories shared by two or
more packages become real directories, everything else is linked whole.

Usage:
  belay [flags] [PACKAGE...]

Flags:
  -C, --dir DIR       repo root (default: the belay.toml or git root found
                      by walking up from the current directory)
      --home DIR      target home (default: $HOME)
  -P, --personal      also deploy personal packages
  -n, --check         dry run: print the plan; exit 1 if anything would change
      --no-prune      do not remove stale links
  -q, --quiet         only print changes and errors
      --version       print the version

Exit codes: 0 ok, 1 changes pending (--check), 2 conflicts or errors.
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("belay", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }

	var (
		dir      string
		home     string
		personal bool
		check    bool
		noPrune  bool
		quiet    bool
		showVer  bool
	)
	fs.StringVar(&dir, "C", "", "repo root")
	fs.StringVar(&dir, "dir", "", "repo root")
	fs.StringVar(&home, "home", "", "target home")
	fs.BoolVar(&personal, "P", false, "also deploy personal packages")
	fs.BoolVar(&personal, "personal", false, "also deploy personal packages")
	fs.BoolVar(&check, "n", false, "dry run")
	fs.BoolVar(&check, "check", false, "dry run")
	fs.BoolVar(&noPrune, "no-prune", false, "skip pruning")
	fs.BoolVar(&quiet, "q", false, "quiet")
	fs.BoolVar(&quiet, "quiet", false, "quiet")
	fs.BoolVar(&showVer, "version", false, "print version")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if showVer {
		fmt.Fprintf(stdout, "belay %s\n", version)
		return 0
	}
	if home == "" {
		home = os.Getenv("HOME")
	}
	if home == "" {
		fmt.Fprintln(stderr, "belay: --home is required when $HOME is unset")
		return 2
	}
	home, err := filepath.Abs(home)
	if err != nil {
		fmt.Fprintf(stderr, "belay: %v\n", err)
		return 2
	}
	repo, err := resolve(dir)
	if err != nil {
		fmt.Fprintf(stderr, "belay: %v\n", err)
		return 2
	}
	cfg, err := manifest.Load(filepath.Join(repo, "belay.toml"))
	if err != nil {
		fmt.Fprintf(stderr, "belay: %v\n", err)
		return 2
	}
	p, err := plan.Build(cfg, plan.Options{
		RepoRoot: repo,
		Home:     home,
		Personal: personal,
		Packages: fs.Args(),
		NoPrune:  noPrune,
	})
	if err != nil {
		fmt.Fprintf(stderr, "belay: %v\n", err)
		return 2
	}

	for _, a := range p.Actions {
		fmt.Fprintln(stdout, formatAction(a, home))
	}

	if check {
		switch {
		case p.HasConflicts():
			return 2
		case p.HasChanges():
			if !quiet {
				fmt.Fprintln(stdout, "belay: changes pending")
			}
			return 1
		default:
			if !quiet {
				fmt.Fprintln(stdout, "belay: in sync")
			}
			return 0
		}
	}

	res := apply.Run(p.Actions, repo)
	for _, err := range res.Errors {
		fmt.Fprintf(stderr, "belay: %v\n", err)
	}
	if !quiet {
		fmt.Fprintf(stdout, "belay: %d applied, %d conflicts, %d errors\n",
			res.Applied, res.Conflicts, len(res.Errors))
	}
	if len(res.Errors) > 0 || res.Conflicts > 0 {
		return 2
	}
	return 0
}

// resolve finds the repo root: the flag, else the nearest belay.toml walking
// up, else the git toplevel, else the current directory.
func resolve(dir string) (string, error) {
	if dir != "" {
		return filepath.Abs(dir)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if found := walkUp(cwd, func(d string) bool { return exists(filepath.Join(d, "belay.toml")) }); found != "" {
		return found, nil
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

func formatAction(a plan.Action, home string) string {
	target := plan.Abbrev(a.Target, home)
	switch a.Type {
	case plan.Create:
		return "+ " + target
	case plan.Relink:
		return "~ " + target
	case plan.Migrate:
		return "~ " + target + " (" + a.Detail + ")"
	case plan.Replace:
		return "~ " + target + " (" + a.Detail + ")"
	case plan.Prune:
		return "- " + target
	case plan.Conflict:
		return "! " + target + " (" + a.Detail + ")"
	}
	return string(a.Type) + " " + target
}
