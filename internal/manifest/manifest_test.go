package manifest_test

import (
	"testing"

	"github.com/sfrieds3/belay/internal/manifest"
)

func TestParse(t *testing.T) {
	m, err := manifest.Parse(`
skip = ["README*", "tests", ".DS_Store"]

[groups.nvim]
link = { "~/.config/nvim" = "nvim/dot-config/nvim" }

[groups.pi]
files = { "~/.pi/agent" = "pi-agent/dot-pi/agent" }
link  = { "~/.pi/agent/skills" = "pi-skills/dot-pi/agent/skills" }
skip  = ["private"]

[profiles.personal.groups.pi-personal]
files = { "~/.pi/agent" = "pi-agent-personal/dot-pi/agent" }
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Skip) != 3 {
		t.Fatalf("skip = %v", m.Skip)
	}
	if got := m.Groups["pi"].Files["~/.pi/agent"]; got != "pi-agent/dot-pi/agent" {
		t.Fatalf("pi files = %q", got)
	}
	if got := m.Groups["pi"].Skip; len(got) != 1 || got[0] != "private" {
		t.Fatalf("pi skip = %v", got)
	}
	if got := m.Profiles["personal"].Groups["pi-personal"].Files["~/.pi/agent"]; got != "pi-agent-personal/dot-pi/agent" {
		t.Fatalf("profile files = %q", got)
	}
}

func TestParseErrors(t *testing.T) {
	for _, text := range []string{
		`skip = [`,
		"[groups.a]\nlink = { '' = 'x' }",
	} {
		if _, err := manifest.Parse(text); err == nil {
			t.Fatalf("expected error for %q", text)
		}
	}
}
