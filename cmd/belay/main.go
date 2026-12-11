// Command belay links a dotfiles repo into place from an explicit manifest.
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

const usageText = `belay links a dotfiles repo into place from an explicit manifest.

Usage:
  belay [flags]

Flags:
  -C, --dir DIR        repo root (default: directory containing belay.toml,
                       found by walking up from the current directory)
  -c, --config FILE    manifest (default: <dir>/belay.toml)
      --home DIR       target home (default: $HOME); "~" in targets expands here
  -p, --profile NAME   also apply [profiles.NAME] (repeatable)
      --only NAME      restrict to named groups (repeatable)
  -n, --check          dry run: print the plan; exit 1 if anything would change
      --no-prune       do not remove stale links
  -q, --quiet          only print changes and errors
      --version        print the version

Exit codes: 0 ok, 1 changes pending (--check), 2 conflicts or errors.
`

type stringsFlag []string

func (s *stringsFlag) String() string { return strings.Join(*s, ",") }
func (s *stringsFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("belay", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }

	var (
		dir     string
		config  string
		home    string
		check   bool
		noPrune bool
		quiet   bool
		showVer bool
	)
	var profiles, only stringsFlag
	fs.StringVar(&dir, "C", "", "repo root")
	fs.StringVar(&dir, "dir", "", "repo root")
	fs.StringVar(&config, "c", "", "manifest file")
	fs.StringVar(&config, "config", "", "manifest file")
	fs.StringVar(&home, "home", "", "target home")
	fs.Var(&profiles, "p", "profile to apply")
	fs.Var(&profiles, "profile", "profile to apply")
	fs.Var(&only, "only", "restrict to group")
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
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "belay: unexpected argument %q\n", fs.Arg(0))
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

	repo, manifestPath, err := resolve(dir, config)
	if err != nil {
		fmt.Fprintf(stderr, "belay: %v\n", err)
		return 2
	}
	m, err := manifest.Load(manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "belay: %v\n", err)
		return 2
	}
	p, err := plan.Build(m, plan.Options{
		RepoRoot: repo,
		Home:     home,
		Profiles: profiles,
		Only:     only,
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

// resolve finds the repo root and manifest path.
func resolve(dir, config string) (repo, manifestPath string, err error) {
	if dir != "" {
		repo, err = filepath.Abs(dir)
		if err != nil {
			return "", "", err
		}
		if config == "" {
			return repo, filepath.Join(repo, "belay.toml"), nil
		}
		manifestPath, err = filepath.Abs(config)
		return repo, manifestPath, err
	}
	if config != "" {
		manifestPath, err = filepath.Abs(config)
		if err != nil {
			return "", "", err
		}
		return filepath.Dir(manifestPath), manifestPath, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", "", err
	}
	for d := cwd; ; d = filepath.Dir(d) {
		candidate := filepath.Join(d, "belay.toml")
		if _, err := os.Stat(candidate); err == nil {
			return d, candidate, nil
		}
		if filepath.Dir(d) == d {
			return "", "", fmt.Errorf("no belay.toml found from %s; use --dir or --config", cwd)
		}
	}
}

func formatAction(a plan.Action, home string) string {
	target := plan.Abbrev(a.Target, home)
	switch a.Type {
	case plan.Create:
		return "+ " + target
	case plan.Relink:
		return "~ " + target
	case plan.Migrate:
		return "~ " + target + " (folded directory -> files)"
	case plan.Prune:
		return "- " + target
	case plan.Conflict:
		return "! " + target + " (" + a.Detail + ")"
	}
	return string(a.Type) + " " + target
}
