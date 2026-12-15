//go:build unix

package apply

import (
	"errors"
	"syscall"
)

// crossDevice reports whether err is a rename refused because src and dst are
// on different filesystems.
func crossDevice(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}
