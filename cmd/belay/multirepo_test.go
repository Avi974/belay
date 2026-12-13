package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setupTwo makes two repos, each with one package landing in ~/.config/common,
// plus a home.
func setupTwo(t *testing.T) (repoA, repoB, home string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	repoA, repoB, home = filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "home")
	write(t, filepath.Join(repoA, "pa", "dot-config", "common", "a.conf"), "a")
	write(t, filepath.Join(repoB, "pb", "dot-config", "common", "b.conf"), "b")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	return repoA, repoB, home
}

func TestLocalRepos(t *testing.T) {
	repoA, repoB, home := setupTwo(t)
	localConfig(t, fmt.Sprintf("repos = [%q, %q]\n", repoA, repoB))

	code, out, stderr := exec(t, "--home", home, "-n")
	if code != 1 {
		t.Fatalf("multi-repo --check = %d, want 1 (out=%q stderr=%q)", code, out, stderr)
	}
	for _, want := range []string{"+ ~/.config/common", "+ ~/.config/common/a.conf", "+ ~/.config/common/b.conf"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q: %q", want, out)
		}
	}

	// -C is repeatable and overrides the local repos.
	code, out, _ = exec(t, "-C", repoA, "-C", repoB, "--home", home, "-n")
	if code != 1 || !strings.Contains(out, "b.conf") {
		t.Fatalf("-C twice = %d %q", code, out)
	}
}

func TestPerRepoScoping(t *testing.T) {
	repoA, repoB, home := setupTwo(t)
	write(t, filepath.Join(repoA, "pa", "only.conf"), "only")
	localConfig(t, fmt.Sprintf(`repos = [%q, %q]

[projects.%q.links]
"~/.only" = "pa/only.conf"
`, repoA, repoB, repoA))

	code, out, _ := exec(t, "--home", home, "-n")
	if code != 1 || !strings.Contains(out, "+ ~/.only") {
		t.Fatalf("scoped link = %d %q", code, out)
	}
	if strings.Count(out, "~/.only") != 1 {
		t.Fatalf("scoped link applied more than once: %q", out)
	}

}

func TestUnscopedLocalLinksWithMultipleRepos(t *testing.T) {
	repoA, repoB, home := setupTwo(t)
	write(t, filepath.Join(repoA, "pa", "x.conf"), "x")
	localConfig(t, fmt.Sprintf("repos = [%q, %q]\n\n[links]\n\"~/.x\" = \"pa/x.conf\"\n", repoA, repoB))

	code, _, stderr := exec(t, "--home", home, "-n")
	if code != 2 || !strings.Contains(stderr, "[projects]") {
		t.Fatalf("unscoped local links = %d %q", code, stderr)
	}
}

func TestProfileSelection(t *testing.T) {
	repoA, repoB, home := setupTwo(t)
	write(t, filepath.Join(repoA, "personal", "mine", "dot-config", "mine", "x"), "mine")
	write(t, filepath.Join(repoA, ".belay", "config.toml"), `[optional.personal]

[profiles.work]
with = ["personal"]

[profiles.other]
`)
	localConfig(t, fmt.Sprintf("repos = [%q, %q]\n", repoA, repoB))

	code, out, _ := exec(t, "--home", home, "-n")
	if code != 1 || strings.Contains(out, "~/.config/mine") {
		t.Fatalf("without a profile = %d %q", code, out)
	}

	// The active profile comes from the local config...
	localConfig(t, fmt.Sprintf("repos = [%q, %q]\nprofile = \"work\"\n", repoA, repoB))
	code, out, _ = exec(t, "--home", home, "-n")
	if code != 1 || !strings.Contains(out, "+ ~/.config/mine") {
		t.Fatalf("with the work profile = %d %q", code, out)
	}

	// ...and --profile overrides it.
	code, out, _ = exec(t, "--home", home, "--profile", "other", "-n")
	if code != 1 || strings.Contains(out, "~/.config/mine") {
		t.Fatalf("--profile other = %d %q", code, out)
	}
}

func TestProfileRepos(t *testing.T) {
	repoA, repoB, home := setupTwo(t)
	localConfig(t, fmt.Sprintf("repos = [%q, %q]\n", repoA, repoB))

	// Both repos fold ~/.config and link both files individually.
	code, out, _ := exec(t, "--home", home, "-n")
	if code != 1 || !strings.Contains(out, "b.conf") {
		t.Fatalf("both repos = %d %q", code, out)
	}

	localConfig(t, fmt.Sprintf(`repos = [%q, %q]
profile = "solo"

[profiles.solo]
repos = [%q]
`, repoA, repoB, repoA))
	code, out, _ = exec(t, "--home", home, "-n")
	if code != 1 || strings.Contains(out, "b.conf") {
		t.Fatalf("profile repos = %d %q", code, out)
	}
}

func TestUnknownProfile(t *testing.T) {
	repoA, _, home := setupTwo(t)
	localConfig(t, fmt.Sprintf("repos = [%q]\nprofile = \"typo\"\n", repoA))

	code, _, stderr := exec(t, "--home", home, "-n")
	if code != 2 || !strings.Contains(stderr, "unknown profile") {
		t.Fatalf("unknown profile = %d %q", code, stderr)
	}
}

func TestMissingRepoRoot(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	missing := filepath.Join(t.TempDir(), "nope")
	localConfig(t, fmt.Sprintf("repos = [%q]\n", missing))

	code, _, stderr := exec(t, "-n")
	if code != 2 || !strings.Contains(stderr, "no such file") {
		t.Fatalf("missing repo = %d %q", code, stderr)
	}
}

func TestConfigPathsUseRealHome(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	write(t, filepath.Join(fakeHome, "dotfiles", "pa", "dot-config", "common", "a.conf"), "a")
	home := filepath.Join(t.TempDir(), "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	localConfig(t, "repos = [\"~/dotfiles\"]\n")

	// --home is the deployment target; ~ in the config still means $HOME.
	code, out, stderr := exec(t, "--home", home, "-n")
	if code != 1 || !strings.Contains(out, "+ ~/.config") {
		t.Fatalf("config paths with --home = %d %q %q", code, out, stderr)
	}
}
