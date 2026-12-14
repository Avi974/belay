package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestJSONCheckAndApply(t *testing.T) {
	repo, home := setupCLI(t)
	target := filepath.Join(home, ".config", "nvim")
	source := filepath.Join(repo, "nvim", "dot-config", "nvim")
	common := []string{"-C", repo, "--home", home, "--json", "--quiet", "--color", "always"}

	code, out, stderr := exec(t, append(common, "--check", "nvim")...)
	check := decodeReport(t, 1, code, out, stderr)
	want := []jsonAction{{Type: "create", Target: filepath.Dir(target)}, {Type: "create", Target: target, Source: source}}
	if check.Mode != "check" || check.Summary != (jsonSummary{Changes: 2}) || !slices.Equal(check.Actions, want) {
		t.Fatalf("unexpected check report: %s", out)
	}
	if _, err := os.Lstat(filepath.Dir(target)); !os.IsNotExist(err) {
		t.Fatalf("check should not create the target directory: %v", err)
	}

	code, out, stderr = exec(t, append(common, "nvim")...)
	result := decodeReport(t, 0, code, out, stderr)
	if result.Mode != "apply" || result.Summary != (jsonSummary{Changes: 2, Applied: 2}) || !slices.Equal(result.Actions, check.Actions) {
		t.Fatalf("unexpected apply report: %s", out)
	}
	dest, err := filepath.EvalSymlinks(target)
	resolved, resolveErr := filepath.EvalSymlinks(source)
	if err != nil || resolveErr != nil || dest != resolved {
		t.Fatalf("apply did not create %s -> %s: %q, %v (source error: %v)", target, source, dest, err, resolveErr)
	}

	code, out, stderr = exec(t, append(common, "--check", "nvim")...)
	decodeReport(t, 0, code, out, stderr)
	wantEmpty := `{"mode":"check","actions":[],"summary":{"changes":0,"applied":0,"conflicts":0,"errors":0},"errors":[]}`
	if strings.TrimSpace(out) != wantEmpty {
		t.Fatalf("unexpected empty report: %s", out)
	}
}

func TestJSONConflictsAndMissingSources(t *testing.T) {
	repo, home := setupCLI(t)
	target := filepath.Join(home, ".config", "nvim")
	write(t, target, "keep")
	write(t, filepath.Join(repo, ".belay", "config.toml"), "[links]\n\"~/.missing\" = \"extras/missing\"\n")
	for _, flags := range [][]string{{"--check"}, nil} {
		code, out, stderr := exec(t, append([]string{"-C", repo, "--home", home, "--json"}, flags...)...)
		report := decodeReport(t, 2, code, out, stderr)
		wantApplied := 1 // git deploys even though nvim conflicts.
		if len(flags) != 0 {
			wantApplied = 0
		}
		if report.Summary != (jsonSummary{Changes: 1, Applied: wantApplied, Conflicts: 1}) {
			t.Fatalf("unexpected conflict report: %s", out)
		}
		if !slices.ContainsFunc(report.Actions, func(a jsonAction) bool {
			return a.Type == "conflict" && a.Target == target && a.Detail != ""
		}) || !slices.ContainsFunc(report.Actions, func(a jsonAction) bool {
			return a.Type == "missing" && a.Target == filepath.Join(home, ".missing") && a.Source == filepath.Join(repo, "extras", "missing")
		}) {
			t.Fatalf("missing conflict or missing-source action: %s", out)
		}
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
		t.Fatalf("conflicting target changed: %q, %v", data, err)
	}
}

func TestJSONApplyErrors(t *testing.T) {
	repo, home := setupCLI(t)
	// A directory at the home copy of init.lua conflicts with the repo
	// file during the adopt merge (not during planning).
	target := filepath.Join(home, ".config", "nvim")
	write(t, filepath.Join(target, "init.lua", "keep"), "keep")
	code, out, stderr := exec(t, "-C", repo, "--home", home, "--json", "--adopt", "nvim")
	report := decodeReport(t, 2, code, out, stderr)
	if report.Summary != (jsonSummary{Changes: 1, Errors: 1}) || len(report.Errors) != 1 || !strings.Contains(report.Errors[0], "adopt "+target+":") {
		t.Fatalf("unexpected apply error report: %s", out)
	}
}

func TestJSONUnsupportedModes(t *testing.T) {
	for _, args := range [][]string{{"status", "--json"}, {"--names", "--json"}, {"--version", "--json"}} {
		code, out, stderr := exec(t, args...)
		if code != 2 || out != "" || !strings.Contains(stderr, "--json is only for deployment and --check") {
			t.Errorf("%v: got %d, stdout=%q, stderr=%q", args, code, out, stderr)
		}
	}
}

func decodeReport(t *testing.T, wantCode, code int, out, stderr string) jsonReport {
	t.Helper()
	var report jsonReport
	if code != wantCode || stderr != "" {
		t.Fatalf("exit = %d, want %d; stdout=%q, stderr=%q", code, wantCode, out, stderr)
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid JSON report: %v: %q", err, out)
	}
	if report.Actions == nil || report.Errors == nil {
		t.Fatalf("report must contain actions and errors arrays: %s", out)
	}
	return report
}
