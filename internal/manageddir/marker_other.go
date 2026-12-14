//go:build !darwin && !linux

package manageddir

import "errors"

func Mark(string)          {}
func IsMarked(string) bool { return false }
func Remove(string) error  { return errors.ErrUnsupported }
