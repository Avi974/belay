package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestUnlinkPreviewAndApply(t *testing.T) {
	repo, home := setupCLI(t)
	config := filepath.Join(repo, ".belay", "config.toml")
	write(t, config, `[optional.personal]
[optional.work]
[optional.work.links]
"~/.work" = "work/mine2/dot-config/mine2/x"
`)
	common := []string{"-C", repo, "--home", home}
	if code, out, stderr := exec(t, append(common, "--with", "all")...); code != 0 {
		t.Fatalf("deploy = %d, stdout=%q, stderr=%q", code, out, stderr)
	}
	unlink := append([]string{"unlink"}, common...)
	code, out, stderr := exec(t, append(unlink, "nvim", "work", "-n", "-q")...)
	if code != 1 || stderr != "" || strings.Contains(out, "belay:") {
		t.Fatalf("quiet preview = %d, stdout=%q, stderr=%q", code, out, stderr)
	}
	for _, target := range []string{".config/nvim", ".config/mine2", ".work"} {
		path := filepath.Join(home, target)
		if !strings.Contains(out, "- ~/"+target) || !isLink(path) {
			t.Errorf("preview did not report and keep %s: %q", target, out)
		}
	}
	code, out, stderr = exec(t, append(unlink, "nvim", "work")...)
	if code != 0 || stderr != "" {
		t.Fatalf("unlink = %d, stdout=%q, stderr=%q", code, out, stderr)
	}
	for _, target := range []string{".config/nvim", ".config/mine2", ".work"} {
		if _, err := os.Lstat(filepath.Join(home, target)); !os.IsNotExist(err) {
			t.Errorf("%s was not removed: %v", target, err)
		}
	}
	for _, target := range []string{".config/git", ".config/mine"} {
		if !isLink(filepath.Join(home, target)) {
			t.Errorf("unselected link %s did not survive", target)
		}
	}
	if got := readFile(t, filepath.Join(repo, "nvim/dot-config/nvim/init.lua")); got != "vim" {
		t.Errorf("repo file contents changed: %q", got)
	}
	code, out, stderr = exec(t, append(unlink, "-n", "nvim", "work")...)
	if code != 0 || !strings.Contains(out, "in sync") || stderr != "" {
		t.Fatalf("check after unlink = %d, stdout=%q, stderr=%q", code, out, stderr)
	}
}

func TestUnlinkJSONIgnoresProfileSelections(t *testing.T) {
	repo, home := setupCLI(t)
	if code, out, stderr := exec(t, "-C", repo, "--home", home, "--with", "personal"); code != 0 {
		t.Fatalf("deploy = %d, stdout=%q, stderr=%q", code, out, stderr)
	}
	localConfig(t, fmt.Sprintf(`profile = "demo"

[profiles.demo]
repos = [%q]
packages = ["git"]
with = ["personal"]
`, repo))
	target := filepath.Join(home, ".config/nvim")
	source := filepath.Join(repo, "nvim/dot-config/nvim")
	args := []string{"unlink", "--home", home, "--json", "--color", "always"}
	code, out, stderr := exec(t, append(args, "--check", "nvim")...)
	check := decodeReport(t, 1, code, out, stderr)
	if check.Mode != "check" || check.Summary != (jsonSummary{Changes: 1}) ||
		len(check.Actions) != 1 || check.Actions[0].Type != "unlink" ||
		check.Actions[0].Target != target || check.Actions[0].Source != source || !isLink(target) {
		t.Fatalf("unexpected unlink check report: %s", out)
	}

	code, out, stderr = exec(t, append(args, "nvim")...)
	result := decodeReport(t, 0, code, out, stderr)
	if result.Mode != "apply" || result.Summary != (jsonSummary{Changes: 1, Applied: 1}) ||
		!slices.Equal(result.Actions, check.Actions) {
		t.Fatalf("unexpected unlink apply report: %s", out)
	}
	for _, unselected := range []string{".config/git", ".config/mine"} {
		if !isLink(filepath.Join(home, unselected)) {
			t.Errorf("profile-selected link %s did not survive", unselected)
		}
	}
}

func TestUnlinkRejectsInvalidSelections(t *testing.T) {
	repo, home := setupCLI(t)
	common := []string{"-C", repo, "--home", home}
	if code, out, stderr := exec(t, common...); code != 0 {
		t.Fatalf("deploy = %d, stdout=%q, stderr=%q", code, out, stderr)
	}
	unlink := append([]string{"unlink"}, common...)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "empty", want: "requires at least one package or optional group"},
		{name: "unknown", args: []string{"nvim", "nope"}, want: "nope"},
		{name: "with", args: []string{"--with", "work", "nvim"}, want: "not defined"},
		{name: "short with", args: []string{"-w", "work", "nvim"}, want: "not defined"},
		{name: "adopt", args: []string{"nvim", "--adopt=false"}, want: "not defined"},
		{name: "no-prune", args: []string{"--no-prune", "nvim"}, want: "not defined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, stderr := exec(t, append(unlink, tc.args...)...)
			if code != 2 || out != "" || !strings.Contains(stderr, tc.want) {
				t.Fatalf("unlink %v = %d, stdout=%q, stderr=%q", tc.args, code, out, stderr)
			}
			if !isLink(filepath.Join(home, ".config/nvim")) {
				t.Fatal("invalid selection removed a link")
			}
		})
	}
}

func TestUnlinkProfileScopesRepos(t *testing.T) {
	repoA, repoB, home := setupTwo(t)
	write(t, filepath.Join(repoB, "pa", "dot-config", "other", "config"), "other")
	if code, out, stderr := exec(t, "-C", repoA, "-C", repoB, "--home", home); code != 0 {
		t.Fatalf("deploy = %d, stdout=%q, stderr=%q", code, out, stderr)
	}
	localConfig(t, fmt.Sprintf(`repos = [%q, %q]

[profiles.solo]
repos = [%q]
`, repoA, repoB, repoA))
	code, out, stderr := exec(t, "unlink", "--home", home, "--profile", "solo", "pa")
	if code != 0 || stderr != "" {
		t.Fatalf("unlink = %d, stdout=%q, stderr=%q", code, out, stderr)
	}
	if _, err := os.Lstat(filepath.Join(home, ".config/common/a.conf")); !os.IsNotExist(err) {
		t.Errorf("selected repo link was not removed: %v", err)
	}
	for _, unselected := range []string{".config/common/b.conf", ".config/other"} {
		if !isLink(filepath.Join(home, unselected)) {
			t.Errorf("unselected repo link %s did not survive", unselected)
		}
	}
}
