package apply

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/sfrieds3/belay/internal/manageddir"
	"github.com/sfrieds3/belay/internal/plan"
)

// makeDir marks the requested directory only when we actually create it.
// MkdirAll on the parent retains the existing behavior for missing ancestors.
func makeDir(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		if os.IsExist(err) {
			return os.MkdirAll(path, 0o755)
		}
		return err
	}
	manageddir.Mark(path)
	return nil
}

func unlink(a plan.Action, roots []string) error {
	real, err := plan.UnlinkParentIsReal(a)
	if err != nil {
		return err
	}
	if !real {
		return fmt.Errorf("refusing to unlink through a missing or non-directory parent")
	}
	if a.Type == plan.RemoveDir {
		return manageddir.Remove(a.Target)
	}
	if a.Source == "" {
		return fmt.Errorf("refusing to unlink without an expected destination")
	}
	return prune(a.Target, roots, a.Source)
}
