//go:build !unix

package apply

// crossDevice reports whether err is a rename refused because src and dst are
// on different filesystems. Only unix renames report it.
func crossDevice(err error) bool {
	return false
}
