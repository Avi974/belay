package main

import (
	"strings"
	"testing"
)

func TestCompletionScripts(t *testing.T) {
	for _, shell := range []string{"zsh", "bash", "fish"} {
		code, out, stderr := exec(t, "completion", shell)
		if code != 0 {
			t.Fatalf("completion %s = %d, want 0 (stderr=%q)", shell, code, stderr)
		}
		jsonFlag := "--json"
		if shell == "fish" {
			jsonFlag = "-l json"
		}
		if !strings.Contains(out, jsonFlag) {
			t.Errorf("completion %s missing --json", shell)
		}
		for _, want := range []string{"belay --names", "belay unlink --names", "status"} {
			if !strings.Contains(out, want) {
				t.Errorf("completion %s missing %q", shell, want)
			}
		}
	}

	code, _, stderr := exec(t, "completion", "nope")
	if code != 2 {
		t.Fatalf("completion nope = %d, want 2", code)
	}
	if !strings.Contains(stderr, "usage: belay completion") {
		t.Errorf("completion nope stderr = %q", stderr)
	}
}

func TestNames(t *testing.T) {
	repo, _ := setupCLI(t)

	code, out, stderr := exec(t, "-C", repo, "--names")
	if code != 0 {
		t.Fatalf("--names = %d, want 0 (stderr=%q)", code, stderr)
	}
	want := "git\nmine\nmine2\nnvim\npersonal\nwork\n"
	if out != want {
		t.Fatalf("--names = %q, want %q", out, want)
	}
}

func TestNamesWithoutHome(t *testing.T) {
	repo, _ := setupCLI(t)
	t.Setenv("HOME", "")

	for _, command := range [][]string{nil, {"unlink"}} {
		args := append(command, "-C", repo, "--names")
		code, out, stderr := exec(t, args...)
		if code != 0 || out != "git\nmine\nmine2\nnvim\npersonal\nwork\n" || stderr != "" {
			t.Errorf("%v --names without HOME = %d, stdout=%q, stderr=%q", command, code, out, stderr)
		}
	}
}
