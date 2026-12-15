//go:build unix

package apply

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sfrieds3/belay/internal/plan"
)

// crossVolume makes every rename fail the way it does when the repo and home
// sit on different mounts.
func crossVolume(t *testing.T) {
	t.Helper()
	orig := rename
	rename = func(src, dst string) error {
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { rename = orig })
}

func TestMoveFileAcrossFilesystems(t *testing.T) {
	crossVolume(t)
	root := t.TempDir()
	src, dst := filepath.Join(root, "home", "f"), filepath.Join(root, "repo", "f")
	write(t, src, "content")
	if err := os.Chmod(src, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := move(src, dst); err != nil {
		t.Fatalf("move: %v", err)
	}
	if got := readFile(t, dst); got != "content" {
		t.Fatalf("dst = %q, want the file copied", got)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("dst mode = %v, want 0755 preserved", info.Mode().Perm())
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("source survived the move: %v", err)
	}
}

func TestMoveTreeAcrossFilesystems(t *testing.T) {
	crossVolume(t)
	root := t.TempDir()
	src, dst := filepath.Join(root, "home", ".app"), filepath.Join(root, "repo", "dot-app")
	write(t, filepath.Join(src, "a.conf"), "a")
	write(t, filepath.Join(src, "sub", "b.conf"), "b")
	symlink(t, filepath.FromSlash("../a.conf"), filepath.Join(src, "sub", "rel"))
	foreign := filepath.Join(root, "elsewhere")
	write(t, foreign, "x")
	symlink(t, foreign, filepath.Join(src, "abs"))

	if err := move(src, dst); err != nil {
		t.Fatalf("move: %v", err)
	}
	if got := readFile(t, filepath.Join(dst, "a.conf")); got != "a" {
		t.Fatalf("a.conf = %q, want it copied", got)
	}
	if got := readFile(t, filepath.Join(dst, "sub", "b.conf")); got != "b" {
		t.Fatalf("sub/b.conf = %q, want it copied", got)
	}
	// Symlinks are recreated as links, never followed.
	if dest, err := os.Readlink(filepath.Join(dst, "sub", "rel")); err != nil || dest != filepath.FromSlash("../a.conf") {
		t.Fatalf("rel link = %q, %v; want it kept relative", dest, err)
	}
	if dest, err := os.Readlink(filepath.Join(dst, "abs")); err != nil || dest != foreign {
		t.Fatalf("abs link = %q, %v; want it kept absolute", dest, err)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("source survived the move: %v", err)
	}
}

func TestAdoptFileAcrossFilesystems(t *testing.T) {
	crossVolume(t)
	root := t.TempDir()
	repo, home := filepath.Join(root, "repo"), filepath.Join(root, "home")
	target := filepath.Join(home, ".gitconfig")
	source := filepath.Join(repo, "dot-gitconfig")
	write(t, target, "[user]\n")

	res := Run([]plan.Action{{Type: plan.Adopt, Target: target, Source: source}}, []string{repo})
	if len(res.Errors) > 0 || res.Applied != 1 {
		t.Fatalf("adopt = %+v, want it applied", res)
	}
	if got := readFile(t, source); got != "[user]\n" {
		t.Fatalf("source = %q, want the adopted file", got)
	}
	assertLinkTo(t, target, source)
}

func TestAdoptDirAcrossFilesystems(t *testing.T) {
	crossVolume(t)
	root := t.TempDir()
	repo, home := filepath.Join(root, "repo"), filepath.Join(root, "home")
	target := filepath.Join(home, ".config", "demo")
	source := filepath.Join(repo, "demo", "dot-config", "demo")
	write(t, filepath.Join(target, "a.conf"), "a")

	res := Run([]plan.Action{{Type: plan.Adopt, Target: target, Source: source}}, []string{repo})
	if len(res.Errors) > 0 || res.Applied != 1 {
		t.Fatalf("adopt = %+v, want it applied", res)
	}
	if got := readFile(t, filepath.Join(source, "a.conf")); got != "a" {
		t.Fatalf("a.conf = %q, want the whole tree moved in", got)
	}
	assertLinkTo(t, target, source)
}

func TestMergeAcrossFilesystems(t *testing.T) {
	crossVolume(t)
	root := t.TempDir()
	repo, home := filepath.Join(root, "repo"), filepath.Join(root, "home")
	target := filepath.Join(home, ".app")
	source := filepath.Join(repo, "pkg", "dot-app")
	write(t, filepath.Join(source, "kept"), "repo kept")
	write(t, filepath.Join(target, "new"), "home new")

	res := Run([]plan.Action{{Type: plan.Adopt, Target: target, Source: source}}, []string{repo})
	if len(res.Errors) > 0 || res.Applied != 1 {
		t.Fatalf("adopt = %+v, want it applied", res)
	}
	if got := readFile(t, filepath.Join(source, "kept")); got != "repo kept" {
		t.Fatalf("kept = %q, want the repo copy untouched", got)
	}
	if got := readFile(t, filepath.Join(source, "new")); got != "home new" {
		t.Fatalf("new = %q, want it merged in", got)
	}
	assertLinkTo(t, target, source)
}

// assertLinkTo fails unless link is a symlink resolving to want.
func assertLinkTo(t *testing.T, link, want string) {
	t.Helper()
	dest, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("%s is not a link: %v", link, err)
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(link), dest)
	}
	if filepath.Clean(dest) != want {
		t.Fatalf("%s -> %s, want %s", link, dest, want)
	}
}

func TestMoveSymlinkOntoExistingAcrossFilesystems(t *testing.T) {
	crossVolume(t)
	root := t.TempDir()
	src, dst := filepath.Join(root, "home", "link"), filepath.Join(root, "repo", "link")
	write(t, dst, "old")
	symlink(t, filepath.Join(root, "elsewhere"), src)

	if err := move(src, dst); err != nil {
		t.Fatalf("move: %v", err)
	}
	if dest, err := os.Readlink(dst); err != nil || dest != filepath.Join(root, "elsewhere") {
		t.Fatalf("dst = %q, %v; want the symlink replacing the file", dest, err)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("source survived the move: %v", err)
	}
}

// A copy that fails part way must leave both the source and the existing
// destination in place, with no staging directory behind.
func TestMoveKeepsDestinationWhenCopyFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission-based failure cannot be triggered as root")
	}
	crossVolume(t)
	root := t.TempDir()
	src, dst := filepath.Join(root, "home", "tree"), filepath.Join(root, "repo", "tree")
	write(t, filepath.Join(src, "a-ok"), "ok")
	write(t, filepath.Join(src, "b-unreadable"), "secret")
	if err := os.Chmod(filepath.Join(src, "b-unreadable"), 0o000); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dst, "existing"), "keep me")

	if err := move(src, dst); err == nil {
		t.Fatal("move succeeded, want the unreadable file to fail the copy")
	}
	if got := readFile(t, filepath.Join(dst, "existing")); got != "keep me" {
		t.Fatalf("existing = %q, want the destination untouched after a failed copy", got)
	}
	if got := readFile(t, filepath.Join(src, "a-ok")); got != "ok" {
		t.Fatalf("a-ok = %q, want the source untouched after a failed copy", got)
	}
	entries, err := os.ReadDir(filepath.Dir(dst))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".belay-move-") {
			t.Fatalf("staging directory %q left behind", e.Name())
		}
	}
}
