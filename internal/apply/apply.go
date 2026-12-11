// Package apply executes a plan against the filesystem.
package apply

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sfrieds3/belay/internal/plan"
)

// Result reports what happened.
type Result struct {
	Applied   int
	Conflicts int
	Errors    []error
}

// Run applies the non-conflict actions in order and returns the result.
// Conflicts are counted but never touched.
func Run(actions []plan.Action, repoRoot string) Result {
	var res Result
	for _, a := range actions {
		if a.IsConflict() {
			res.Conflicts++
			continue
		}
		if err := one(a, repoRoot); err != nil {
			res.Errors = append(res.Errors, fmt.Errorf("%s %s: %w", a.Type, a.Target, err))
			continue
		}
		res.Applied++
	}
	return res
}

func one(a plan.Action, repoRoot string) error {
	switch a.Type {
	case plan.Create, plan.Migrate:
		if a.Type == plan.Migrate {
			if err := os.Remove(a.Target); err != nil {
				return err
			}
			return os.MkdirAll(a.Target, 0o755)
		}
		// A create with no source is a directory.
		if a.Source == "" {
			return os.MkdirAll(a.Target, 0o755)
		}
		return link(a.Target, a.Source, false)
	case plan.Relink:
		return link(a.Target, a.Source, true)
	case plan.Prune:
		return prune(a.Target, repoRoot)
	}
	return fmt.Errorf("unknown action %q", a.Type)
}

func link(target, source string, replace bool) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if replace {
		if err := os.Remove(target); err != nil {
			return err
		}
	}
	rel, err := filepath.Rel(filepath.Dir(target), source)
	if err != nil {
		return err
	}
	return os.Symlink(rel, target)
}

// prune removes target only if it is still a symlink pointing into the repo.
// It refuses to delete anything else, even if the plan is stale.
func prune(target, repoRoot string) error {
	info, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("refusing to prune non-symlink")
	}
	dest, err := os.Readlink(target)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(target), dest)
	}
	dest = filepath.Clean(dest)
	root := filepath.Clean(repoRoot)
	if dest != root && !strings.HasPrefix(dest, root+string(filepath.Separator)) {
		return fmt.Errorf("refusing to prune foreign symlink %s", dest)
	}
	return os.Remove(target)
}
