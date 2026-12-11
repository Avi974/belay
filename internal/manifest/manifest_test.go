package manifest_test

import (
	"path/filepath"
	"testing"

	"github.com/sfrieds3/belay/internal/manifest"
)

func TestParse(t *testing.T) {
	m, err := manifest.Parse(`
personal = "work"
shared = ["ssh", "~/.local/bin"]
skip = ["*.swp"]
`)
	if err != nil {
		t.Fatal(err)
	}
	if m.Personal != "work" {
		t.Fatalf("personal = %q", m.Personal)
	}
	if len(m.Shared) != 2 || m.Shared[0] != "ssh" {
		t.Fatalf("shared = %v", m.Shared)
	}
	if len(m.Skip) != 1 || m.Skip[0] != "*.swp" {
		t.Fatalf("skip = %v", m.Skip)
	}
}

func TestDefaults(t *testing.T) {
	m, err := manifest.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	if m.Personal != manifest.DefaultPersonal {
		t.Fatalf("personal = %q", m.Personal)
	}
	if len(m.Shared) != 0 || len(m.Skip) != 0 {
		t.Fatalf("unexpected defaults: %v %v", m.Shared, m.Skip)
	}

	// A missing file loads the defaults too.
	m, err = manifest.Load(filepath.Join(t.TempDir(), "belay.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Personal != manifest.DefaultPersonal {
		t.Fatalf("personal = %q", m.Personal)
	}
}

func TestParseErrors(t *testing.T) {
	for _, text := range []string{
		`skip = [`,
		`groups = []`,
		`[groups.nvim]
link = { "~/.config/nvim" = "nvim" }`,
		`personal = "../outside"`,
		`personal = "."`,
		`shared = [""]`,
	} {
		if _, err := manifest.Parse(text); err == nil {
			t.Fatalf("expected error for %q", text)
		}
	}
}
