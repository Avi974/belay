// Package apply executes a plan against the filesystem.
package apply

import (
	"fmt"
	"io"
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
// Conflicts are counted but never touched. roots are the repos the plan
// manages; links into any of them are stored relative, others absolute.
func Run(actions []plan.Action, roots []string) Result {
	var res Result
	for _, a := range actions {
		if a.IsConflict() {
			res.Conflicts++
			continue
		}
		if a.Type == plan.Missing {
			// A missing config link source is reported by the plan and changes
			// nothing here, so it is neither applied nor an error.
			continue
		}
		if err := one(a, roots); err != nil {
			res.Errors = append(res.Errors, fmt.Errorf("%s %s: %w", a.Type, a.Target, err))
			continue
		}
		res.Applied++
	}
	return res
}

func one(a plan.Action, roots []string) error {
	switch a.Type {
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
		return makeDir(a.Target)
	case plan.Create:
		// A create with no source is a directory.
		if a.Source == "" {
			return makeDir(a.Target)
		}
		return link(a.Target, a.Source, false, roots)
	case plan.Relink:
		return link(a.Target, a.Source, true, roots)
	case plan.Replace:
		return replace(a.Target, a.Source, roots)
	case plan.Adopt:
		return adopt(a.Target, a.Source, roots)
	case plan.Prune:
		return prune(a.Target, roots, "")
	case plan.UnlinkLink, plan.RemoveDir:
		return unlink(a, roots)
	}
	return fmt.Errorf("unknown action %q", a.Type)
}

// link creates target as a symlink to source. Sources inside the repo are
// linked relatively so a moved repo keeps working; sources outside it (explicit
// config links) are linked absolutely.
func link(target, source string, replace bool, roots []string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	dest := source
	if withinAny(source, roots) {
		rel, err := filepath.Rel(filepath.Dir(target), source)
		if err != nil {
			return err
		}
		dest = rel
	}
	if replace {
		return relink(target, dest)
	}
	return os.Symlink(dest, target)
}

// relink stages the new link on the same filesystem, then replaces the old
// link in one rename. dest is already relative to the final link's location
// when needed; it doesn't need to resolve in the staging directory.
func relink(target, dest string) error {
	dir, err := os.MkdirTemp(filepath.Dir(target), ".belay-relink-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	tmp := filepath.Join(dir, "link")
	if err := os.Symlink(dest, tmp); err != nil {
		return err
	}
	info, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("refusing to relink non-symlink")
	}
	return os.Rename(tmp, target)
}

// withinAny reports whether path is inside any root, lexically.
func withinAny(path string, roots []string) bool {
	path = filepath.Clean(path)
	for _, root := range roots {
		root = filepath.Clean(root)
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// replace swaps a real directory for one link after checking that it holds
// only directories and repo-owned symlinks, including dangling ones.
func replace(target, source string, roots []string) error {
	var dirs, links []string
	err := filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, path)
			return nil
		}
		if path == target || d.Type()&os.ModeSymlink == 0 {
			return fmt.Errorf("refusing to replace directory: unexpected entry %s", path)
		}
		dest, err := os.Readlink(path)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(filepath.Dir(path), dest)
		}
		if !withinAny(dest, roots) {
			return fmt.Errorf("refusing to replace directory: %s points outside the repos", path)
		}
		links = append(links, path)
		return nil
	})
	if err != nil {
		return err
	}
	// Only remove validated links, and re-check ownership before unlinking.
	for _, path := range links {
		if err := prune(path, roots, ""); err != nil {
			return err
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := os.Remove(dirs[i]); err != nil {
			return err
		}
	}
	return link(target, source, false, roots)
}

// adopt moves a real target into its source, then links the target to it. A
// missing source is created by moving the target there whole. A file target replaces the source file; a directory target is merged into the
// source directory, where the target's version wins on a name collision (the
// repo copy is versioned and recoverable, the home copy is not). Symlinks are
// never adopted, and our own links inside a directory target are dropped
// rather than merged: moving them into the repo would overwrite the very files
// they point at.
func adopt(target, source string, roots []string) error {
	info, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to adopt a symlink")
	}
	sourceInfo, err := os.Lstat(source)
	if os.IsNotExist(err) {
		// Nothing in the repo yet (belay add): the target moves in whole.
		if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
			return err
		}
		if err := move(target, source); err != nil {
			return err
		}
		return link(target, source, false, roots)
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		if !sourceInfo.IsDir() || sourceInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to adopt directory into non-directory %s", source)
		}
		if err := checkMerge(target, source, roots); err != nil {
			return err
		}
		if err := merge(target, source, roots); err != nil {
			return err
		}
		if err := os.RemoveAll(target); err != nil {
			return err
		}
	} else {
		if sourceInfo.IsDir() {
			return fmt.Errorf("refusing to adopt file into directory %s", source)
		}
		if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
			return err
		}
		if err := move(target, source); err != nil {
			return err
		}
	}
	return link(target, source, false, roots)
}

// checkMerge validates that adopting from into to would not mix a file and a
// directory at the same path, before anything is moved. Our own links are
// skipped, as merge drops them.
func checkMerge(from, to string, roots []string) error {
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range entries {
		src, dst := filepath.Join(from, e.Name()), filepath.Join(to, e.Name())
		if own, err := ownLink(src, roots); err != nil {
			return err
		} else if own {
			continue
		}
		si, err := os.Lstat(src)
		if err != nil {
			return err
		}
		di, err := os.Lstat(dst)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if si.IsDir() != di.IsDir() {
			return fmt.Errorf("refusing to adopt: %s is a %s but %s is a %s", src, entryKind(si), dst, entryKind(di))
		}
		if si.IsDir() && si.Mode()&os.ModeSymlink == 0 {
			if err := checkMerge(src, dst, roots); err != nil {
				return err
			}
		}
	}
	return nil
}

// merge moves every entry of from into to, recursing where both are real
// directories and replacing the destination otherwise. Our own links (symlinks
// into one of the repos) are left behind: they only mirror repo content, and
// the caller removes from afterwards.
func merge(from, to string, roots []string) error {
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range entries {
		src, dst := filepath.Join(from, e.Name()), filepath.Join(to, e.Name())
		if own, err := ownLink(src, roots); err != nil {
			return err
		} else if own {
			continue
		}
		di, err := os.Lstat(dst)
		if err == nil && di.IsDir() && di.Mode()&os.ModeSymlink == 0 {
			if err := merge(src, dst, roots); err != nil {
				return err
			}
			continue
		}
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := move(src, dst); err != nil {
			return err
		}
	}
	return nil
}

// rename is os.Rename, swapped in tests to simulate a move between volumes.
var rename = os.Rename

// move renames src to dst. A rename cannot cross filesystems, so an EXDEV
// refusal falls back to copying the tree and removing the source only once the
// copy is complete, so a failed copy leaves the original in place.
func move(src, dst string) error {
	err := rename(src, dst)
	if err == nil || !crossDevice(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}

	// Stage the copy in dst's own directory, then rename it into place: the
	// final rename stays on one filesystem, and a copy that fails part way
	// leaves both the source and any existing destination untouched.
	dir, err := os.MkdirTemp(filepath.Dir(dst), ".belay-move-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	staged := filepath.Join(dir, "entry")
	if err := copyTree(src, staged); err != nil {
		return err
	}
	if err := os.Rename(staged, dst); err != nil {
		// A rename replaces a file or a symlink but not a directory. The copy is
		// complete by now, so clearing the destination loses nothing.
		if rmErr := os.RemoveAll(dst); rmErr != nil {
			return err
		}
		if err := os.Rename(staged, dst); err != nil {
			return err
		}
	}
	return os.RemoveAll(src)
}

// copyTree copies a file, symlink, or directory tree to dst, preserving modes
// and recreating symlinks as symlinks rather than following them.
func copyTree(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		dest, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(dest, dst)
	case info.IsDir():
		if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
			return err
		}
		// MkdirAll is subject to the umask; the copy keeps the source mode.
		if err := os.Chmod(dst, info.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	default:
		return copyFile(src, dst, info.Mode().Perm())
	}
}

// copyFile copies src to dst with the given mode.
func copyFile(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	// O_CREATE applies the umask; the copy keeps the source mode.
	if err := out.Chmod(mode); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// ownLink reports whether path is a symlink that resolves lexically into one
// of the repos.
func ownLink(path string, roots []string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return false, nil
	}
	dest, err := os.Readlink(path)
	if err != nil {
		return false, err
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(path), dest)
	}
	return withinAny(dest, roots), nil
}

// entryKind names a file type for error messages.
func entryKind(info fs.FileInfo) string {
	switch {
	case info.IsDir():
		return "directory"
	case info.Mode()&os.ModeSymlink != 0:
		return "symlink"
	default:
		return "file"
	}
}

// prune removes target only if it is still a symlink pointing into one of the
// repos. It refuses to delete anything else, even if the plan is stale.
func prune(target string, roots []string, expected string) error {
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
	if !withinAny(dest, roots) {
		return fmt.Errorf("refusing to prune foreign symlink %s", dest)
	}
	if expected != "" && dest != expected {
		return fmt.Errorf("refusing to unlink changed symlink %s", dest)
	}
	return os.Remove(target)
}
