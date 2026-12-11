package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupCLI(t *testing.T) (repo, home string) {
	t.Helper()
	root := t.TempDir()
	repo, home = filepath.Join(root, "repo"), filepath.Join(root, "home")
	for _, d := range []string{repo, home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(repo, "nvim"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "nvim", "init.lua"), []byte("vim"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "belay.toml"), []byte(`
[groups.nvim]
link = { "~/.config/nvim" = "nvim" }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo, home
}

func exec(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	code = run(args, &out, &errs)
	return code, out.String(), errs.String()
}

func TestExitCodes(t *testing.T) {
	repo, home := setupCLI(t)
	common := []string{"-C", repo, "--home", home}

	code, out, _ := exec(t, append(common, "--check")...)
	if code != 1 {
		t.Fatalf("--check before apply = %d, want 1 (out=%q)", code, out)
	}
	if !strings.Contains(out, "+ ~/.config/nvim") {
		t.Fatalf("--check output missing action: %q", out)
	}
	if _, err := os.Lstat(filepath.Join(home, ".config/nvim")); err == nil {
		t.Fatal("--check modified the filesystem")
	}

	code, _, errOut := exec(t, common...)
	if code != 0 {
		t.Fatalf("apply = %d, want 0 (stderr=%q)", code, errOut)
	}

	code, out, _ = exec(t, append(common, "--check")...)
	if code != 0 {
		t.Fatalf("--check after apply = %d, want 0 (out=%q)", code, out)
	}
	if !strings.Contains(out, "in sync") {
		t.Fatalf("expected in-sync summary, got %q", out)
	}

	// A real file at the target is a conflict: exit 2 and untouched.
	target := filepath.Join(home, ".config/nvim")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ = exec(t, append(common, "--check")...)
	if code != 2 {
		t.Fatalf("--check conflict = %d, want 2 (out=%q)", code, out)
	}
	if !strings.Contains(out, "! ~/.config/nvim") {
		t.Fatalf("conflict not reported: %q", out)
	}
	code, _, _ = exec(t, common...)
	if code != 2 {
		t.Fatalf("apply conflict = %d, want 2", code)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
		t.Fatalf("conflicting file changed: %q %v", data, err)
	}
}

func TestFlags(t *testing.T) {
	repo, home := setupCLI(t)

	code, out, _ := exec(t, "--version")
	if code != 0 || !strings.Contains(out, "belay dev") {
		t.Fatalf("--version = %d %q", code, out)
	}

	// -q hides the summary but keeps changes.
	code, out, _ = exec(t, "-C", repo, "--home", home, "-q", "-n")
	if code != 1 || strings.Contains(out, "changes pending") {
		t.Fatalf("quiet check = %d %q", code, out)
	}

	// Unknown manifest location is an error.
	code, _, stderr := exec(t, "-c", filepath.Join(t.TempDir(), "nope.toml"))
	if code != 2 || !strings.Contains(stderr, "belay:") {
		t.Fatalf("missing manifest = %d %q", code, stderr)
	}

	// Unknown group is an error.
	code, _, _ = exec(t, "-C", repo, "--home", home, "--only", "nope")
	if code != 2 {
		t.Fatalf("unknown --only = %d, want 2", code)
	}
}
