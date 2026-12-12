// Package apply executes a plan against the filesystem.
package apply

import (
	"fmt"
	"io/fs"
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
	case plan.Missing:
		// A missing config link source is reported by the plan, not applied.
		return nil
	case plan.Migrate:
		info, err := os.Lstat(a.Target)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("refusing to migrate non-symlink")
		}
		if err := os.Remove(a.Target); err != nil {
			return err
		}
		return os.MkdirAll(a.Target, 0o755)
	case plan.Create:
		// A create with no source is a directory.
		if a.Source == "" {
			return os.MkdirAll(a.Target, 0o755)
		}
		return link(a.Target, a.Source, false, repoRoot)
	case plan.Relink:
		return link(a.Target, a.Source, true, repoRoot)
	case plan.Replace:
		return replace(a.Target, a.Source, repoRoot)
	case plan.Prune:
		return prune(a.Target, repoRoot)
	}
	return fmt.Errorf("unknown action %q", a.Type)
}

// link creates target as a symlink to source. Sources inside the repo are
// linked relatively so a moved repo keeps working; sources outside it (explicit
// config links) are linked absolutely.
func link(target, source string, replace bool, repoRoot string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if replace {
		if err := os.Remove(target); err != nil {
			return err
		}
	}
	dest := source
	if within(source, repoRoot) {
		rel, err := filepath.Rel(filepath.Dir(target), source)
		if err != nil {
			return err
		}
		dest = rel
	}
	return os.Symlink(dest, target)
}

// within reports whether path is root or below it, lexically.
func within(path, root string) bool {
	path, root = filepath.Clean(path), filepath.Clean(root)
	if path == root {
		return true
	}
	return strings.HasPrefix(path, root+string(filepath.Separator))
}

// replace swaps a directory for one link, but only after re-checking that the
// directory holds nothing but symlinks and empty dirs: the plan is a snapshot
// and the filesystem may have changed since.
func replace(target, source, repoRoot string) error {
	err := filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == target {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink == 0 {
			return fmt.Errorf("refusing to replace directory: %s is not a symlink", path)
		}
		dest, err := os.Readlink(path)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(filepath.Dir(path), dest)
		}
		dest, root := filepath.Clean(dest), filepath.Clean(repoRoot)
		if dest != root && !strings.HasPrefix(dest, root+string(filepath.Separator)) {
			return fmt.Errorf("refusing to replace directory: %s points outside the repo", path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Remove only the links and empty directories, deepest first.
	var dirs []string
	err = filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == target {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, path)
			return nil
		}
		return os.Remove(path)
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := os.Remove(dirs[i]); err != nil {
			return err
		}
	}
	if err := os.Remove(target); err != nil {
		return err
	}
	return link(target, source, false, repoRoot)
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
