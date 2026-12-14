package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStatusReportsDriftWithoutApplying(t *testing.T) {
	repo, home := setupCLI(t)
	config := filepath.Join(home, ".config")
	if err := os.Mkdir(config, 0o755); err != nil {
		t.Fatal(err)
	}
	gitSource := filepath.Join(repo, "git/dot-config/git")
	foreign := filepath.Join(t.TempDir(), "missing")
	for target, dest := range map[string]string{
		".config/git":     gitSource,
		".config/old":     filepath.Join(repo, "git/deleted"),
		".config/foreign": foreign,
		".unrelated":      foreign,
	} {
		if err := os.Symlink(dest, filepath.Join(home, target)); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"status", "-C", repo, "--home", home}
	checkStatus(t, 1, args, []string{
		"managed " + repo + " [git]: ~/.config/git ->",
		"dangling managed " + repo + " [git]: ~/.config/old ->",
		"dangling foreign: ~/.config/foreign ->",
		"create: + ~/.config/nvim", "prune: - ~/.config/old",
	}, []string{"~/.unrelated", "~/.config/git/config"})
	checkStatus(t, 1, append(args, "--no-prune", "--quiet"), []string{"dangling managed", "dangling foreign"}, []string{"prune:", "[git]: ~/.config/git"})
	if _, err := os.Lstat(filepath.Join(config, "nvim")); !os.IsNotExist(err) {
		t.Fatalf("status created nvim: %v", err)
	}
	if _, err := os.Readlink(filepath.Join(config, "old")); err != nil {
		t.Fatalf("status pruned old: %v", err)
	}
}

func TestStatusAutomaticOptionalGroups(t *testing.T) {
	repo, home := setupCLI(t)
	write(t, filepath.Join(repo, ".belay", "config.toml"), fmt.Sprintf(`
[optional.personal]
when = { os = %q }
[optional.work]
when = { os = "other" }
`, runtime.GOOS))
	args := []string{"status", "-C", repo, "--home", home}
	checkStatus(t, 1, args, []string{"create: + ~/.config/mine\n"}, []string{"~/.config/mine2"})
	checkStatus(t, 1, append(args, "nvim"), []string{"create: + ~/.config/nvim\n"}, []string{"~/.config/mine"})
}

func TestStatusPackageNameEscape(t *testing.T) {
	repo, home := setupCLI(t)
	write(t, filepath.Join(repo, "status/dot-demo"), "demo")
	checkStatus(t, 1, []string{"status", "-C", repo, "--home", home, "status"}, []string{"create: + ~/.demo"}, []string{"~/.config"})
	checkStatus(t, 1, []string{"--check", "-C", repo, "--home", home, "--", "status"}, []string{"+ ~/.demo"}, []string{"~/.config"})
}

func TestStatusAcrossReposAndProfiles(t *testing.T) {
	repoA, repoB, home := setupTwo(t)
	write(t, filepath.Join(repoA, "extras/demo/dot-config/demo"), "demo")
	write(t, filepath.Join(repoA, ".belay/config.toml"), "[optional.extras]\n[profiles.full]\nwith = ['extras']\n[profiles.base]\n")
	localConfig(t, fmt.Sprintf("repos = [%q, %q]\nprofile = 'full'\n", repoA, repoB))
	args := []string{"status", "--home", home}
	checkStatus(t, 1, args, []string{"create: + ~/.config/demo"}, nil)
	if code, _, stderr := exec(t, "--home", home); code != 0 {
		t.Fatalf("deploy = %d: %s", code, stderr)
	}
	checkStatus(t, 0, append(args, "--profile", "base"), []string{
		"managed " + repoA + " [pa]:", "managed " + repoB + " [pb]:", "[demo]: ~/.config/demo", "in sync",
	}, []string{"prune:", "create:"})
	checkStatus(t, 2, append(args, "-C", repoA, "--profile", "base"), []string{"foreign: ~/.config/common/b.conf", "conflict:"}, []string{"prune: - ~/.config/common/b.conf"})
}

func TestStatusDoesNotScanBehindForeignAncestor(t *testing.T) {
	repo, home := setupCLI(t)
	write(t, filepath.Join(repo, "git/dot-config/nvim/extra"), "extra")
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(outside, "nvim"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo, "deleted"), filepath.Join(outside, "nvim/orphan")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, ".config")); err != nil {
		t.Fatal(err)
	}
	args := []string{"-C", repo, "--home", home}
	checkStatus(t, 2, append([]string{"status", "--adopt"}, args...), []string{
		"foreign: ~/.config ->", "conflict: ! ~/.config",
	}, []string{"prune:", "orphan"})
	checkStatus(t, 2, append([]string{"--check"}, args...), []string{"! ~/.config"}, []string{"orphan"})
}

func TestStatusWrongAndBrokenDestinations(t *testing.T) {
	repo, home := setupCLI(t)
	packageDir := filepath.Join(repo, "demo")
	write(t, filepath.Join(packageDir, "another"), "other")
	if err := os.Symlink("vanished", filepath.Join(packageDir, "dot-broken")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(packageDir, "dot-correct"), "correct")
	for target, dest := range map[string]string{
		".broken":  filepath.Join(packageDir, "dot-broken"),
		".correct": filepath.Join(packageDir, "another"),
	} {
		if err := os.Symlink(dest, filepath.Join(home, target)); err != nil {
			t.Fatal(err)
		}
	}
	checkStatus(t, 1, []string{"status", "-C", repo, "--home", home, "demo"}, []string{
		"dangling managed " + repo + " [demo]: ~/.broken", "relink: ~ ~/.correct",
	}, []string{"relink: ~ ~/.broken", "~/.config"})
	if dest, err := os.Readlink(filepath.Join(home, ".correct")); err != nil || dest != filepath.Join(packageDir, "another") {
		t.Fatalf("status relinked target: %q, %v", dest, err)
	}
}

func TestStatusConfigLinksAndConflicts(t *testing.T) {
	repo, home := setupCLI(t)
	external := t.TempDir()
	source := filepath.Join(external, "source")
	outsideTarget := filepath.Join(external, "placed")
	write(t, source, "value")
	if err := os.Symlink(source, outsideTarget); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(repo, ".belay/config.toml"), fmt.Sprintf("[links]\n%q = %q\n'~/.not-created/link' = 'missing'\n", outsideTarget, source))
	write(t, filepath.Join(home, ".config/git"), "keep")
	args := []string{"status", "-C", repo, "--home", home, "--adopt"}
	checkStatus(t, 2, args, []string{
		"managed " + repo + " [links]: " + outsideTarget + " -> " + source,
		"conflict: ! ~/.config/git", "missing: ? ~/.not-created/link",
	}, []string{"adopt:"})
	if data, err := os.ReadFile(filepath.Join(home, ".config/git")); err != nil || string(data) != "keep" {
		t.Fatalf("status modified conflict: %q, %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(home, ".not-created")); !os.IsNotExist(err) {
		t.Fatalf("status created config parent: %v", err)
	}
}

func checkStatus(t *testing.T, wantCode int, args, want, absent []string) {
	t.Helper()
	code, out, stderr := exec(t, args...)
	if code != wantCode || stderr != "" {
		t.Fatalf("%v: exit %d, want %d; stdout=%q stderr=%q", args, code, wantCode, out, stderr)
	}
	for _, text := range want {
		if !strings.Contains(out, text) {
			t.Errorf("output missing %q: %s", text, out)
		}
	}
	for _, text := range absent {
		if strings.Contains(out, text) {
			t.Errorf("output unexpectedly contains %q: %s", text, out)
		}
	}
}
