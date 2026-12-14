package plan

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Pending is a real target that is about to move into the repo. The plan reads
// Source as if it already held Target's contents, so a layout can be planned
// (and its conflicts found) before anything moves, and Target is adopted.
type Pending struct {
	Target string
	Source string
}

// overlay reads the repo filesystem with a pending move applied: paths at or
// below the pending source read from the pending target, and missing ancestors
// of the source read as directories holding it. A nil overlay is the plain
// filesystem.
type overlay struct {
	src, dst string
}

func newOverlay(p *Pending) *overlay {
	if p == nil {
		return nil
	}
	return &overlay{src: filepath.Clean(p.Source), dst: filepath.Clean(p.Target)}
}

// mapped returns the real path to read for path when it is at or below the
// pending source.
func (o *overlay) mapped(path string) (string, bool) {
	if o == nil || !pathWithin(path, o.src) {
		return path, false
	}
	rel, err := filepath.Rel(o.src, path)
	if err != nil {
		return path, false
	}
	return filepath.Join(o.dst, rel), true
}

// ancestor reports whether path is a strict ancestor of the pending source,
// and if so the name of its child on the way down.
func (o *overlay) ancestor(path string) (string, bool) {
	if o == nil {
		return "", false
	}
	path = filepath.Clean(path)
	if path == o.src || !pathWithin(o.src, path) {
		return "", false
	}
	rel, err := filepath.Rel(path, o.src)
	if err != nil {
		return "", false
	}
	return strings.SplitN(rel, string(filepath.Separator), 2)[0], true
}

func (o *overlay) lstat(path string) (fs.FileInfo, error) {
	if real, ok := o.mapped(path); ok {
		info, err := os.Lstat(real)
		if err != nil {
			return nil, err
		}
		return renamedInfo{info, filepath.Base(path)}, nil
	}
	info, err := os.Lstat(path)
	if err != nil && os.IsNotExist(err) {
		if _, ok := o.ancestor(path); ok {
			return dirInfo(filepath.Base(path)), nil
		}
	}
	return info, err
}

func (o *overlay) readDir(path string) ([]fs.DirEntry, error) {
	if real, ok := o.mapped(path); ok {
		return os.ReadDir(real)
	}
	entries, err := os.ReadDir(path)
	child, isAncestor := o.ancestor(path)
	if !isAncestor {
		return entries, err
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range entries {
		if e.Name() == child {
			return entries, nil
		}
	}
	info, err := o.lstat(filepath.Join(path, child))
	if err != nil {
		return nil, err
	}
	entries = append(entries, fs.FileInfoToDirEntry(info))
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

// renamedInfo reports a real file's info under the name it will have.
type renamedInfo struct {
	fs.FileInfo
	name string
}

func (r renamedInfo) Name() string { return r.name }

// dirInfo is a directory that will exist once the pending move happens.
type dirInfo string

func (d dirInfo) Name() string       { return string(d) }
func (d dirInfo) Size() int64        { return 0 }
func (d dirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o755 }
func (d dirInfo) ModTime() time.Time { return time.Time{} }
func (d dirInfo) IsDir() bool        { return true }
func (d dirInfo) Sys() any           { return nil }
