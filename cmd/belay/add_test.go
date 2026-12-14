package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func TestAddFileNewPackage(t *testing.T) {
	repo, home := setupCLI(t)
	write(t, filepath.Join(home, ".demorc"), "demo")

	code, out, stderr := exec(t, "add", "-C", repo, "--home", home, filepath.Join(home, ".demorc"), "demo")
	if code != 0 {
		t.Fatalf("add = %d (out=%q stderr=%q)", code, out, stderr)
	}
	if !strings.Contains(out, "> ~/.demorc") {
		t.Fatalf("adopt not printed: %q", out)
	}
	source := filepath.Join(repo, "demo", "dot-demorc")
	if got := readFile(t, source); got != "demo" {
		t.Fatalf("source = %q", got)
	}
	if !isLink(filepath.Join(home, ".demorc")) || readFile(t, filepath.Join(home, ".demorc")) != "demo" {
		t.Fatal("target not linked to the source")
	}
	// Only the added package deployed.
	if _, err := os.Lstat(filepath.Join(home, ".config", "nvim")); err == nil {
		t.Fatal("add deployed other packages")
	}
	// A follow-up full run is in sync for the new package.
	if code, out, _ := exec(t, "-C", repo, "--home", home, "-n", "demo"); code != 0 {
		t.Fatalf("check after add = %d (%q)", code, out)
	}
}

func TestAddNestedDirIntoExistingPackage(t *testing.T) {
	repo, home := setupCLI(t)
	// Deploy first so ~/.config is real (shared by nvim and git).
	if code, out, stderr := exec(t, "-C", repo, "--home", home); code != 0 {
		t.Fatalf("deploy = %d (%q %q)", code, out, stderr)
	}
	write(t, filepath.Join(home, ".config", "foo", "foo.conf"), "foo")
	write(t, filepath.Join(home, ".config", "foo", ".hidden"), "h")

	code, out, stderr := exec(t, "add", "~/.config/foo", "git", "-C", repo, "--home", home)
	if code != 0 {
		t.Fatalf("add = %d (out=%q stderr=%q)", code, out, stderr)
	}
	src := filepath.Join(repo, "git", "dot-config", "foo")
	if readFile(t, filepath.Join(src, "foo.conf")) != "foo" || readFile(t, filepath.Join(src, ".hidden")) != "h" {
		t.Fatal("directory not moved into the package")
	}
	if !isLink(filepath.Join(home, ".config", "foo")) {
		t.Fatal("~/.config/foo not linked whole")
	}
	if !isLink(filepath.Join(home, ".config", "git")) {
		t.Fatal("existing package link disturbed")
	}
	if code, out, _ := exec(t, "-C", repo, "--home", home, "-n"); code != 0 {
		t.Fatalf("check after add = %d (%q)", code, out)
	}
}

func TestAddCheckChangesNothing(t *testing.T) {
	repo, home := setupCLI(t)
	write(t, filepath.Join(home, ".demorc"), "demo")

	code, out, _ := exec(t, "add", "-n", "-C", repo, "--home", home, "~/.demorc", "demo")
	if code != 1 || !strings.Contains(out, "> ~/.demorc") || !strings.Contains(out, "would move") {
		t.Fatalf("add -n = %d %q", code, out)
	}
	if isLink(filepath.Join(home, ".demorc")) {
		t.Fatal("dry run linked the target")
	}
	if _, err := os.Lstat(filepath.Join(repo, "demo")); err == nil {
		t.Fatal("dry run created the package")
	}
}

func TestAddRefusesConflictWithoutMoving(t *testing.T) {
	repo, home := setupCLI(t)
	// A real ~/.config/nvim conflicts with the nvim package's own link, so
	// adding another file to nvim must not move anything.
	write(t, filepath.Join(home, ".config", "nvim", "init.lua"), "home")
	write(t, filepath.Join(home, ".config", "other"), "other")

	code, _, stderr := exec(t, "add", "-C", repo, "--home", home, "~/.config/other", "nvim")
	if code != 2 || !strings.Contains(stderr, "has conflicts") {
		t.Fatalf("add with conflict = %d %q", code, stderr)
	}
	if isLink(filepath.Join(home, ".config", "other")) {
		t.Fatal("target moved despite the conflict")
	}
	if _, err := os.Lstat(filepath.Join(repo, "nvim", "dot-config", "other")); err == nil {
		t.Fatal("source created despite the conflict")
	}
}

func TestAddErrors(t *testing.T) {
	repo, home := setupCLI(t)
	write(t, filepath.Join(home, ".demorc"), "demo")
	write(t, filepath.Join(home, "visible"), "v")
	write(t, filepath.Join(repo, "demo", "dot-demorc"), "repo")
	if err := os.Symlink(filepath.Join(home, ".demorc"), filepath.Join(home, ".alias")); err != nil {
		t.Fatal(err)
	}
	common := []string{"-C", repo, "--home", home}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"~/.demorc"}, "usage"},
		{[]string{"~/.demorc", "demo"}, "already exists in the repo"},
		{[]string{"~/visible", "other"}, "only dot entries"},
		{[]string{"/etc/hosts", "other"}, "not inside home"},
		{[]string{"~/.alias", "other"}, "is a symlink"},
		{[]string{"~/.missing", "other"}, "no such file"},
		{[]string{"~/.demorc", "personal"}, "optional group"},
		{[]string{"~/.demorc", "dot-x"}, "invalid package name"},
		{[]string{"~/.demorc", "a/b"}, "invalid package name"},
	} {
		code, _, stderr := exec(t, append(append([]string{"add"}, common...), tc.args...)...)
		if code != 2 || !strings.Contains(strings.ToLower(stderr), tc.want) {
			t.Errorf("add %v = %d %q, want %q", tc.args, code, stderr, tc.want)
		}
	}
	if readFile(t, filepath.Join(home, ".demorc")) != "demo" || isLink(filepath.Join(home, ".demorc")) {
		t.Fatal("a failed add changed the target")
	}
}

func TestAddRefusesBelayLinksInside(t *testing.T) {
	repo, home := setupCLI(t)
	write(t, filepath.Join(home, ".stuff", "a"), "a")
	if err := os.Symlink(filepath.Join(repo, "git"), filepath.Join(home, ".stuff", "git")); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := exec(t, "add", "-C", repo, "--home", home, "~/.stuff", "stuff")
	if code != 2 || !strings.Contains(stderr, "holds a belay link") {
		t.Fatalf("add with inner belay link = %d %q", code, stderr)
	}
}

func TestDotRel(t *testing.T) {
	for in, want := range map[string]string{
		".demorc":               "dot-demorc",
		".config/demo":          "dot-config/demo",
		".config/demo/.inner":   "dot-config/demo/dot-inner",
		".local/share/demo/app": "dot-local/share/demo/app",
	} {
		if got := dotRel(filepath.FromSlash(in)); got != filepath.FromSlash(want) {
			t.Errorf("dotRel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAddSuggestsSharedParent(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	repo, home := filepath.Join(root, "repo"), filepath.Join(root, "home")
	write(t, filepath.Join(home, ".config", "demo", "demo.conf"), "demo")
	write(t, filepath.Join(home, ".config", "unmanaged"), "keep")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	// The only package under ~/.config would link it whole.
	code, _, stderr := exec(t, "add", "-C", repo, "--home", home, "~/.config/demo", "demo")
	if code != 2 || !strings.Contains(stderr, `shared = ["~/.config"]`) {
		t.Fatalf("add = %d %q", code, stderr)
	}
	write(t, filepath.Join(repo, ".belay", "config.toml"), "shared = [\"~/.config\"]\n")
	if code, out, stderr := exec(t, "add", "-C", repo, "--home", home, "~/.config/demo", "demo"); code != 0 {
		t.Fatalf("add with shared = %d (%q %q)", code, out, stderr)
	}
	if !isLink(filepath.Join(home, ".config", "demo")) || readFile(t, filepath.Join(home, ".config", "unmanaged")) != "keep" {
		t.Fatal("unexpected layout after add")
	}
}

func TestAddIntoOptionalGroupPackage(t *testing.T) {
	repo, home := setupCLI(t)
	write(t, filepath.Join(home, ".minerc"), "m")
	if code, out, stderr := exec(t, "add", "-C", repo, "--home", home, "~/.minerc", "mine"); code != 0 {
		t.Fatalf("add = %d (%q %q)", code, out, stderr)
	}
	if readFile(t, filepath.Join(repo, "personal", "mine", "dot-minerc")) != "m" || !isLink(filepath.Join(home, ".minerc")) {
		t.Fatal("not added to the group's package directory")
	}
}

func TestAddRefusesRelativeLinkOut(t *testing.T) {
	repo, home := setupCLI(t)
	write(t, filepath.Join(home, ".shared", "theme"), "t")
	write(t, filepath.Join(home, ".stuff", "a"), "a")
	if err := os.Symlink("../.shared/theme", filepath.Join(home, ".stuff", "theme")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(home, ".stuff", "inner")); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := exec(t, "add", "-C", repo, "--home", home, "~/.stuff", "stuff")
	if code != 2 || !strings.Contains(stderr, "relative symlink") {
		t.Fatalf("add with relative link out = %d %q", code, stderr)
	}
	// A relative link that stays inside the directory is fine.
	if err := os.Remove(filepath.Join(home, ".stuff", "theme")); err != nil {
		t.Fatal(err)
	}
	if code, out, stderr := exec(t, "add", "-C", repo, "--home", home, "~/.stuff", "stuff"); code != 0 {
		t.Fatalf("add with inner relative link = %d (%q %q)", code, out, stderr)
	}
	if readFile(t, filepath.Join(home, ".stuff", "inner")) != "a" {
		t.Fatal("inner relative link broken by the move")
	}
}
