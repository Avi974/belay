//go:build darwin || linux

// Package manageddir tracks directories belay itself created. The marker lives
// on the directory, not in a state file, and never claims a pre-existing dir.
package manageddir

import (
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

const (
	linuxAttr  = "user.belay.created"
	darwinAttr = "com.belay.created"
)

func attribute() string {
	if runtime.GOOS == "darwin" {
		return darwinAttr
	}
	return linuxAttr
}

// Mark records a newly created directory if its filesystem supports xattrs.
// A missing marker means unlink must leave the directory alone.
func Mark(path string) {
	_ = unix.Lsetxattr(path, attribute(), []byte{1}, unix.XATTR_CREATE)
}

// IsMarked checks the directory itself without following a symlink.
func IsMarked(path string) bool {
	var value [1]byte
	n, err := unix.Lgetxattr(path, attribute(), value[:])
	return err == nil && n == len(value) && value[0] == 1
}

// Remove uses rmdir, not os.Remove, so even a last-minute replacement with a
// symlink or file cannot be removed by a directory action.
func Remove(path string) error {
	if !IsMarked(path) {
		return &os.PathError{Op: "rmdir (not marked by belay)", Path: path, Err: os.ErrPermission}
	}
	return unix.Rmdir(path)
}
