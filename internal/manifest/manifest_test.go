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
	m, err = manifest.Load(filepath.Join(t.TempDir(), manifest.RepoConfigRel))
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
		`[optional.work]
when = { os = "" }`,
		`[optional.work]
when = { hostname = " " }`,
		`[optional.work]
when = { host = "box" }`,
		`[optional.work]
when = { os = ["linux"] }`,
		// repo is local-only.
		`repo = "~/code/dotfiles"`,
	} {
		if _, err := manifest.Parse(text); err == nil {
			t.Fatalf("expected error for %q", text)
		}
	}
}

func TestReservedOptionalGroupName(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		parse      func(string) (*manifest.Config, error)
	}{
		{"repo", "[optional.all]", manifest.Parse},
		{"local", "[optional.all]", manifest.ParseLocal},
		{"project", `[projects."~/demo".optional.all]`, manifest.ParseLocal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.parse(tc.text)
			if err == nil || !strings.Contains(err.Error(), `optional group "all" is reserved for --with all`) {
				t.Fatalf("expected reserved group error, got %v", err)
			}
		})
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

func TestMergeCondition(t *testing.T) {
	repo, err := manifest.Parse("[optional.demo]\nwhen = { os = \"linux\", hostname = \"box\" }")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		local, goos, hostname string
		want                  bool
	}{
		{local: "dir = 'extra'", goos: "linux", hostname: "box", want: true},
		{local: "when = { hostname = 'box' }", goos: "darwin", hostname: "box", want: true},
		{local: "when = {}", goos: "darwin", hostname: "box", want: false},
	} {
		local, err := manifest.ParseLocal("[optional.demo]\n" + tt.local)
		if err != nil {
			t.Fatal(err)
		}
		repo.Merge(local)
		if got := repo.Optional["demo"].When.Matches(tt.goos, tt.hostname); got != tt.want {
			t.Errorf("after merging %q: match = %t, want %t", tt.local, got, tt.want)
		}
	}
}

func TestParseLinks(t *testing.T) {
	m, err := manifest.Parse(`
[links]
"~/.tool.conf" = "extras/tool.conf"
"/etc/demo.conf" = "/srv/demo.conf"

[optional.work.links]
"~/.work.conf" = "work.conf"
`)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Links["~/.tool.conf"]; got != "extras/tool.conf" {
		t.Fatalf("top-level link = %q", got)
	}
	if got := m.Links["/etc/demo.conf"]; got != "/srv/demo.conf" {
		t.Fatalf("absolute link = %q", got)
	}
	if got := m.Optional["work"].Links["~/.work.conf"]; got != "work.conf" {
		t.Fatalf("group link = %q", got)
	}
}

func TestParseLinkErrors(t *testing.T) {
	for _, text := range []string{
		"[links]\n\".tool.conf\" = \"tool.conf\"",    // relative target
		"[links]\n\"~\" = \"tool.conf\"",             // home itself
		"[links]\n\"~/.tool.conf\" = \"\"",           // empty source
		"[links]\n\"~/.tool.conf\" = \"../outside\"", // escaping source
		"[optional.work.links]\n\"relative\" = \"x\"",
	} {
		if _, err := manifest.Parse(text); err == nil {
			t.Fatalf("expected error for %q", text)
		}
	}
}

func TestMergeLinks(t *testing.T) {
	repo, err := manifest.Parse(`
[links]
"~/.tool.conf" = "repo.conf"

[optional.work.links]
"~/.work.conf" = "repo-work.conf"
`)
	if err != nil {
		t.Fatal(err)
	}
	local, err := manifest.ParseLocal(`
[links]
"~/.tool.conf" = "local.conf"

[optional.work.links]
"~/.work.conf" = "local-work.conf"
`)
	if err != nil {
		t.Fatal(err)
	}
	repo.Merge(local)
	if got := repo.Links["~/.tool.conf"]; got != "local.conf" {
		t.Fatalf("top-level link = %q, want the local override", got)
	}
	if got := repo.Optional["work"].Links["~/.work.conf"]; got != "local-work.conf" {
		t.Fatalf("group link = %q, want the local override", got)
	}
}

func TestParseProfiles(t *testing.T) {
	m, err := manifest.Parse(`[profiles.work]
with = ["work"]
packages = ["nvim"]`)
	if err != nil {
		t.Fatal(err)
	}
	p := m.Profiles["work"]
	if len(p.With) != 1 || p.With[0] != "work" || len(p.Packages) != 1 || p.Packages[0] != "nvim" {
		t.Fatalf("profile = %+v", p)
	}
}

func TestLocalReposProfilesProjects(t *testing.T) {
	m, err := manifest.ParseLocal(`repos = ["~/dotfiles", "~/work-dotfiles"]
profile = "work"

[profiles.work]
repos = ["~/dotfiles"]

[projects."~/dotfiles"]
shared = ["ssh"]

[projects."~/dotfiles".links]
"~/.x" = "x.conf"
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Repos) != 2 || m.Profile != "work" {
		t.Fatalf("repos = %v profile = %q", m.Repos, m.Profile)
	}
	if got := m.Profiles["work"].Repos; len(got) != 1 || got[0] != "~/dotfiles" {
		t.Fatalf("profile repos = %v", got)
	}
	home := "/home/u"
	proj := m.ProjectFor("/home/u/dotfiles", home)
	if proj == nil || len(proj.Shared) != 1 || proj.Links["~/.x"] != "x.conf" {
		t.Fatalf("project = %+v", proj)
	}
	if got := m.ProjectFor("/home/u/other", home); got != nil {
		t.Fatalf("project for other repo = %+v", got)
	}
}

func TestConfigScopeErrors(t *testing.T) {
	// These are local-only in the repo config.
	for _, text := range []string{
		`repos = ["~/x"]`,
		`profile = "work"`,
		`[profiles.work]
repos = ["~/x"]`,
		`[projects."~/x"]
shared = ["a"]`,
	} {
		if _, err := manifest.Parse(text); err == nil {
			t.Errorf("expected an error for %q", text)
		}
	}
	// A project scope cannot set machine-wide keys.
	for _, text := range []string{
		`[projects."~/x"]
repos = ["~/y"]`,
		`[projects."~/x"]
profile = "work"`,
		`[projects."~/x"]
[projects."~/x".projects."~/y"]
shared = ["a"]`,
	} {
		if _, err := manifest.ParseLocal(text); err == nil {
			t.Errorf("expected an error for %q", text)
		}
	}
}

func TestMergeIgnoresScoping(t *testing.T) {
	cfg, err := manifest.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	local, err := manifest.ParseLocal(`repos = ["~/x"]
profile = "work"

[profiles.work]
with = ["w"]

[projects."~/x"]
shared = ["s"]
`)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Merge(local)
	if len(cfg.Repos) != 0 || cfg.Profile != "" || len(cfg.Profiles) != 0 || len(cfg.Projects) != 0 {
		t.Fatalf("Merge copied scoping keys: %+v", cfg)
	}
}
