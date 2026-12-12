package manifest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sfrieds3/belay/internal/manifest"
)

func TestParse(t *testing.T) {
	m, err := manifest.Parse(`
shared = ["ssh", "~/.local/bin"]
skip = ["*.swp"]

[optional.work]
dir = "personal"

[optional.extra]
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Shared) != 2 || m.Shared[0] != "ssh" {
		t.Fatalf("shared = %v", m.Shared)
	}
	if len(m.Skip) != 1 || m.Skip[0] != "*.swp" {
		t.Fatalf("skip = %v", m.Skip)
	}
	if got := m.Optional["work"].DirFor("work"); got != "personal" {
		t.Fatalf("work dir = %q", got)
	}
	if got := m.Optional["extra"].DirFor("extra"); got != "extra" {
		t.Fatalf("extra dir = %q", got)
	}
	if m.Repo != "" {
		t.Fatalf("repo = %q", m.Repo)
	}
}

func TestDefaults(t *testing.T) {
	m, err := manifest.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Shared) != 0 || len(m.Skip) != 0 || len(m.Optional) != 0 {
		t.Fatalf("unexpected defaults: %v %v %v", m.Shared, m.Skip, m.Optional)
	}

	// A missing file loads the defaults too.
	m, err = manifest.Load(filepath.Join(t.TempDir(), "belay.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Optional) != 0 {
		t.Fatalf("optional = %v", m.Optional)
	}
}

func TestParseErrors(t *testing.T) {
	for _, text := range []string{
		`skip = [`,
		`groups = []`,
		`[groups.nvim]
link = { "~/.config/nvim" = "nvim" }`,
		`personal = "../outside"`,
		`shared = [""]`,
		`[optional.work]
dir = "../outside"`,
		`[optional.work]
dir = "."`,
		`[optional.work]
dir = "/abs"`,
		`[optional.work]
dir = "same"

[optional.extra]
dir = "same"`,
		// repo is local-only.
		`repo = "~/code/dotfiles"`,
	} {
		if _, err := manifest.Parse(text); err == nil {
			t.Fatalf("expected error for %q", text)
		}
	}
}

func TestLocalConfig(t *testing.T) {
	m, err := manifest.ParseLocal(`
repo = "~/code/dotfiles"
shared = ["a"]

[optional.work]
dir = "personal"
`)
	if err != nil {
		t.Fatal(err)
	}
	if m.Repo != "~/code/dotfiles" {
		t.Fatalf("repo = %q", m.Repo)
	}
	if got := m.Optional["work"].DirFor("work"); got != "personal" {
		t.Fatalf("work dir = %q", got)
	}

	// Unknown keys name the file they came from.
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("bogus = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := manifest.LoadLocal(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("unknown key error = %v, want it to mention %s", err, path)
	}

	// A missing local file is fine.
	m, err = manifest.LoadLocal(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil || m.Repo != "" {
		t.Fatalf("missing local = %v %v", m, err)
	}
}

func TestMerge(t *testing.T) {
	repo, err := manifest.Parse(`
shared = ["a"]
skip = ["*.swp"]

[optional.work]
dir = "work"

[optional.base]
`)
	if err != nil {
		t.Fatal(err)
	}
	local, err := manifest.ParseLocal(`
shared = ["b"]
skip = ["*.tmp"]

[optional.work]
dir = "personal"

[optional.extra]
dir = "extra-dir"
`)
	if err != nil {
		t.Fatal(err)
	}
	repo.Merge(local)
	if got := strings.Join(repo.Shared, ","); got != "a,b" {
		t.Fatalf("shared = %q", got)
	}
	if got := strings.Join(repo.Skip, ","); got != "*.swp,*.tmp" {
		t.Fatalf("skip = %q", got)
	}
	if got := repo.Optional["work"].DirFor("work"); got != "personal" {
		t.Fatalf("work dir = %q, want the local override", got)
	}
	if got := repo.Optional["base"].DirFor("base"); got != "base" {
		t.Fatalf("base dir = %q", got)
	}
	if got := repo.Optional["extra"].DirFor("extra"); got != "extra-dir" {
		t.Fatalf("extra dir = %q", got)
	}

	// A local group without a dir keeps the repo dir.
	local, err = manifest.ParseLocal("[optional.work]\n")
	if err != nil {
		t.Fatal(err)
	}
	repo.Merge(local)
	if got := repo.Optional["work"].DirFor("work"); got != "personal" {
		t.Fatalf("work dir = %q after merge without dir", got)
	}
}
