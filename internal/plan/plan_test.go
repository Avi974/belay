package plan_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sfrieds3/belay/internal/apply"
	"github.com/sfrieds3/belay/internal/manifest"
	"github.com/sfrieds3/belay/internal/plan"
)

// setup returns an empty repo and home under one temp dir.
func setup(t *testing.T) (repo, home string) {
	t.Helper()
	root := t.TempDir()
	repo, home = filepath.Join(root, "repo"), filepath.Join(root, "home")
	for _, d := range []string{repo, home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return repo, home
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func build(t *testing.T, repo, home, text string, opts ...func(*plan.Options)) *plan.Plan {
	t.Helper()
	m, err := manifest.Parse(text)
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	o := plan.Options{RepoRoot: repo, Home: home}
	for _, f := range opts {
		f(&o)
	}
	p, err := plan.Build(m, o)
	if err != nil {
		t.Fatalf("build plan: %v", err)
	}
	return p
}

func names(p *plan.Plan, home string) []string {
	var out []string
	for _, a := range p.Actions {
		out = append(out, string(a.Type)+" "+plan.Abbrev(a.Target, home))
	}
	return out
}

func run(t *testing.T, p *plan.Plan, repo string) apply.Result {
	t.Helper()
	res := apply.Run(p.Actions, repo)
	if len(res.Errors) > 0 {
		t.Fatalf("apply errors: %v", res.Errors)
	}
	return res
}

func readlink(t *testing.T, path string) string {
	t.Helper()
	dest, err := os.Readlink(path)
	if err != nil {
		t.Fatalf("readlink %s: %v", path, err)
	}
	return dest
}

func TestFreshDeployAndIdempotent(t *testing.T) {
	repo, home := setup(t)
	write(t, filepath.Join(repo, "nvim", "init.lua"), "vim")
	write(t, filepath.Join(repo, "agent", "a.md"), "a")
	write(t, filepath.Join(repo, "agent", "sub", "b.md"), "b")
	text := `
[groups.nvim]
link = { "~/.config/nvim" = "nvim" }

[groups.pi]
files = { "~/.pi/agent" = "agent" }
`
	p := build(t, repo, home, text)
	want := []string{
		"create ~/.pi/agent",
		"create ~/.pi/agent/sub",
		"create ~/.config/nvim",
		"create ~/.pi/agent/a.md",
		"create ~/.pi/agent/sub/b.md",
	}
	if got := names(p, home); !slices.Equal(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
	run(t, p, repo)

	// Every link is relative and resolves to the source.
	dest := readlink(t, filepath.Join(home, ".config/nvim"))
	if filepath.IsAbs(dest) {
		t.Fatalf("link is absolute: %s", dest)
	}
	if got := filepath.Join(home, ".config", dest); got != filepath.Join(repo, "nvim") {
		t.Fatalf("nvim resolves to %s", got)
	}

	// Second run is a no-op.
	p2 := build(t, repo, home, text)
	if p2.HasChanges() || p2.HasConflicts() {
		t.Fatalf("second run not clean: %v", names(p2, home))
	}
}

func TestConflictsNeverTouched(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, repo, home, target string)
		want  string
	}{
		{
			name: "real file",
			setup: func(t *testing.T, _, _, target string) {
				write(t, target, "precious")
			},
			want: "conflict ~/.config/x",
		},
		{
			name: "real directory",
			setup: func(t *testing.T, _, _, target string) {
				if err := os.MkdirAll(filepath.Join(target, "child"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			want: "conflict ~/.config/x",
		},
		{
			name: "foreign symlink",
			setup: func(t *testing.T, _, home, target string) {
				if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(home, "elsewhere"), target); err != nil {
					t.Fatal(err)
				}
			},
			want: "conflict ~/.config/x",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, home := setup(t)
			write(t, filepath.Join(repo, "x", "f"), "x")
			target := filepath.Join(home, ".config/x")
			tc.setup(t, repo, home, target)
			p := build(t, repo, home, `
[groups.g]
link = { "~/.config/x" = "x" }
`)
			if !p.HasConflicts() {
				t.Fatalf("want conflict, got %v", names(p, home))
			}
			if got := names(p, home); !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("actions = %v, want [%s]", got, tc.want)
			}
			run(t, p, repo)

			// Target is untouched.
			info, err := os.Lstat(target)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "foreign symlink" {
				if info.Mode()&os.ModeSymlink == 0 {
					t.Fatal("foreign symlink replaced")
				}
				if got := readlink(t, target); got != filepath.Join(home, "elsewhere") {
					t.Fatalf("foreign symlink changed to %s", got)
				}
			} else if info.Mode()&os.ModeSymlink != 0 {
				t.Fatal("conflicting target replaced by a symlink")
			}
		})
	}
}

func TestRelinkOurStaleLink(t *testing.T) {
	repo, home := setup(t)
	write(t, filepath.Join(repo, "new", "f"), "new")
	write(t, filepath.Join(repo, "old", "f"), "old")
	target := filepath.Join(home, ".config/x")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo, "old"), target); err != nil {
		t.Fatal(err)
	}
	p := build(t, repo, home, `
[groups.g]
link = { "~/.config/x" = "new" }
`)
	if got := names(p, home); !slices.Equal(got, []string{"relink ~/.config/x"}) {
		t.Fatalf("actions = %v", got)
	}
	run(t, p, repo)
	if got := filepath.Join(home, ".config", readlink(t, target)); got != filepath.Join(repo, "new") {
		t.Fatalf("link resolves to %s", got)
	}
}

func TestMigrateFoldedDirectory(t *testing.T) {
	repo, home := setup(t)
	write(t, filepath.Join(repo, "agent", "a.md"), "a")
	write(t, filepath.Join(repo, "agent", "sub", "b.md"), "b")
	target := filepath.Join(home, ".pi/agent")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	// Old Stow folding: the whole target is one symlink into the repo.
	if err := os.Symlink(filepath.Join(repo, "agent"), target); err != nil {
		t.Fatal(err)
	}
	p := build(t, repo, home, `
[groups.pi]
files = { "~/.pi/agent" = "agent" }
`)
	want := []string{
		"migrate ~/.pi/agent",
		"create ~/.pi/agent/sub",
		"create ~/.pi/agent/a.md",
		"create ~/.pi/agent/sub/b.md",
	}
	if got := names(p, home); !slices.Equal(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
	run(t, p, repo)
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() {
		t.Fatal("migration did not create a real directory")
	}
}

func TestLinkCarvedOutOfFilesTree(t *testing.T) {
	repo, home := setup(t)
	write(t, filepath.Join(repo, "agent", "a.md"), "a")
	write(t, filepath.Join(repo, "agent", "skills", "old.md"), "old")
	write(t, filepath.Join(repo, "skills", "s.md"), "s")
	p := build(t, repo, home, `
[groups.pi]
files = { "~/.pi/agent" = "agent" }
link  = { "~/.pi/agent/skills" = "skills" }
`)
	want := []string{
		"create ~/.pi/agent",
		"create ~/.pi/agent/a.md",
		"create ~/.pi/agent/skills",
	}
	if got := names(p, home); !slices.Equal(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
	run(t, p, repo)
	// The carve-out is a link to the dedicated skills source, not the agent copy.
	if got := filepath.Join(home, ".pi/agent", readlink(t, filepath.Join(home, ".pi/agent/skills"))); got != filepath.Join(repo, "skills") {
		t.Fatalf("skills resolves to %s", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".pi/agent/skills/old.md")); err == nil {
		t.Fatal("files tree leaked into the carved-out link target")
	}
}

func TestSkipPatterns(t *testing.T) {
	repo, home := setup(t)
	for _, f := range []string{"keep.txt", "README.md", "tests/test_x.py", ".DS_Store", "__pycache__/x.pyc", "sub/README.md", "sub/kept.md"} {
		write(t, filepath.Join(repo, "src", f), f)
	}
	write(t, filepath.Join(repo, "src", "private", "secret"), "secret")
	text := `
skip = ["README*", "tests", ".DS_Store", "__pycache__", "*.pyc"]

[groups.g]
files = { "~/dst" = "src" }
skip = ["private"]
`
	p := build(t, repo, home, text)
	want := []string{
		"create ~/dst",
		"create ~/dst/sub",
		"create ~/dst/keep.txt",
		"create ~/dst/sub/kept.md",
	}
	if got := names(p, home); !slices.Equal(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
}

func TestPrune(t *testing.T) {
	repo, home := setup(t)
	write(t, filepath.Join(repo, "cfg", "a.txt"), "a")
	write(t, filepath.Join(repo, "old"), "old")
	target := filepath.Join(home, "cfg")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	mk := func(name, dest string) {
		t.Helper()
		if err := os.Symlink(dest, filepath.Join(target, name)); err != nil {
			t.Fatal(err)
		}
	}
	mk("a.txt", filepath.Join(repo, "cfg/a.txt")) // planned: keep
	mk("stale", filepath.Join(repo, "old"))       // ours, unplanned: prune
	mk("dangling", filepath.Join(repo, "gone"))   // ours, dangling: prune
	mk("foreign", filepath.Join(home, "other"))   // foreign: keep
	write(t, filepath.Join(target, "real.txt"), "real")

	// A stale link next to a link target is pruned too (non-recursive).
	if err := os.Symlink(filepath.Join(repo, "old"), filepath.Join(home, "oldrc")); err != nil {
		t.Fatal(err)
	}
	p := build(t, repo, home, `
[groups.g]
files = { "~/cfg" = "cfg" }
link  = { "~/shellrc" = "cfg/a.txt" }
`)
	run(t, p, repo)
	for _, keep := range []string{"a.txt", "foreign", "real.txt"} {
		if _, err := os.Lstat(filepath.Join(target, keep)); err != nil {
			t.Errorf("%s was removed: %v", keep, err)
		}
	}
	for _, gone := range []string{"stale", "dangling"} {
		if _, err := os.Lstat(filepath.Join(target, gone)); err == nil {
			t.Errorf("%s was not pruned", gone)
		}
	}
	if _, err := os.Lstat(filepath.Join(home, "oldrc")); err == nil {
		t.Error("oldrc was not pruned")
	}
}

func TestNoPrune(t *testing.T) {
	repo, home := setup(t)
	write(t, filepath.Join(repo, "cfg", "a.txt"), "a")
	target := filepath.Join(home, "cfg")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo, "old"), filepath.Join(target, "stale")); err != nil {
		t.Fatal(err)
	}
	p := build(t, repo, home, `
[groups.g]
files = { "~/cfg" = "cfg" }
`, func(o *plan.Options) { o.NoPrune = true })
	for _, a := range p.Actions {
		if a.Type == plan.Prune {
			t.Fatalf("unexpected prune: %v", names(p, home))
		}
	}
}

func TestProfilesAndOnly(t *testing.T) {
	repo, home := setup(t)
	write(t, filepath.Join(repo, "base"), "b")
	write(t, filepath.Join(repo, "extra"), "e")
	text := `
[groups.base]
link = { "~/base" = "base" }

[profiles.personal.groups.extra]
link = { "~/extra" = "extra" }
`
	p := build(t, repo, home, text, func(o *plan.Options) { o.Profiles = []string{"personal"} })
	if got := names(p, home); !slices.Equal(got, []string{"create ~/base", "create ~/extra"}) {
		t.Fatalf("with profile: %v", got)
	}
	p = build(t, repo, home, text, func(o *plan.Options) { o.Only = []string{"base"} })
	if got := names(p, home); !slices.Equal(got, []string{"create ~/base"}) {
		t.Fatalf("with --only: %v", got)
	}
	if _, err := plan.Build(mustParse(t, text), plan.Options{RepoRoot: repo, Home: home, Only: []string{"nope"}}); err == nil {
		t.Fatal("unknown group did not error")
	}
}

func TestOnlyDoesNotPruneOtherGroups(t *testing.T) {
	repo, home := setup(t)
	write(t, filepath.Join(repo, "a"), "a")
	write(t, filepath.Join(repo, "b"), "b")
	// b's link is ours but b is not selected.
	if err := os.Symlink(filepath.Join(repo, "b"), filepath.Join(home, "b")); err != nil {
		t.Fatal(err)
	}
	p := build(t, repo, home, `
[groups.a]
link = { "~/a" = "a" }

[groups.b]
link = { "~/b" = "b" }
`, func(o *plan.Options) { o.Only = []string{"a"} })
	for _, a := range p.Actions {
		if a.Type == plan.Prune {
			t.Fatalf("pruned another group's link: %v", names(p, home))
		}
	}
}

func TestPruneKeepsManifestOwnedLinks(t *testing.T) {
	cases := []struct {
		name       string
		repoFiles  []string
		manifest   string
		deployOpts []func(*plan.Options)
		after      func(t *testing.T, repo, home string)
		opts       func(*plan.Options)
		wantPruned []string
	}{
		{
			name:      "only spares another group's files links",
			repoFiles: []string{"agent/AGENTS.md", "skills/s.md"},
			manifest: `
[groups.agent]
files = { "~/.pi/agent" = "agent" }

[groups.skills]
link = { "~/.pi/agent/skills" = "skills" }
`,
			opts: func(o *plan.Options) { o.Only = []string{"skills"} },
		},
		{
			name:      "default run spares profile files links",
			repoFiles: []string{"base/base.txt", "extra/e.txt"},
			manifest: `
[groups.base]
files = { "~/cfg" = "base" }

[profiles.personal.groups.extra]
files = { "~/cfg/extra" = "extra" }
`,
			deployOpts: []func(*plan.Options){func(o *plan.Options) { o.Profiles = []string{"personal"} }},
		},
		{
			name:      "link to a deleted source file is pruned",
			repoFiles: []string{"cfg/a.txt"},
			manifest: `
[groups.g]
files = { "~/cfg" = "cfg" }
`,
			after: func(t *testing.T, repo, _ string) {
				t.Helper()
				if err := os.Remove(filepath.Join(repo, "cfg/a.txt")); err != nil {
					t.Fatal(err)
				}
			},
			wantPruned: []string{"~/cfg/a.txt"},
		},
		{
			name:      "link to a skipped path is pruned",
			repoFiles: []string{"cfg/kept.txt", "cfg/tests/t.py"},
			manifest: `
skip = ["tests"]

[groups.g]
files = { "~/cfg" = "cfg" }
`,
			after: func(t *testing.T, repo, home string) {
				t.Helper()
				dir := filepath.Join(home, "cfg/tests")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(repo, "cfg/tests/t.py"), filepath.Join(dir, "t.py")); err != nil {
					t.Fatal(err)
				}
			},
			wantPruned: []string{"~/cfg/tests/t.py"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, home := setup(t)
			for _, f := range tc.repoFiles {
				write(t, filepath.Join(repo, f), f)
			}
			run(t, build(t, repo, home, tc.manifest, tc.deployOpts...), repo)
			if tc.after != nil {
				tc.after(t, repo, home)
			}
			var got []string
			var runOpts []func(*plan.Options)
			if tc.opts != nil {
				runOpts = append(runOpts, tc.opts)
			}
			for _, a := range build(t, repo, home, tc.manifest, runOpts...).Actions {
				if a.Type == plan.Prune {
					got = append(got, plan.Abbrev(a.Target, home))
				}
			}
			if !slices.Equal(got, tc.wantPruned) {
				t.Fatalf("pruned = %v, want %v", got, tc.wantPruned)
			}
		})
	}
}

func TestManifestErrors(t *testing.T) {
	repo, home := setup(t)
	write(t, filepath.Join(repo, "a"), "a")
	write(t, filepath.Join(repo, "b"), "b")
	if err := os.MkdirAll(filepath.Join(repo, "bdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		text string
		want string
	}{
		{
			name: "duplicate target",
			text: `
[groups.a]
link = { "~/x" = "a" }

[groups.b]
link = { "~/x" = "b" }
`,
			want: "duplicate target",
		},
		{
			name: "missing source",
			text: `
[groups.a]
link = { "~/x" = "nope" }
`,
			want: "missing source",
		},
		{
			name: "files source is a file",
			text: `
[groups.a]
files = { "~/x" = "a" }
`,
			want: "not a directory",
		},
		{
			name: "files target inside link target",
			text: `
[groups.a]
link  = { "~/x" = "a" }
files = { "~/x/sub" = "bdir" }
`,
			want: "inside link target",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := manifest.Parse(tc.text)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			_, err = plan.Build(m, plan.Options{RepoRoot: repo, Home: home})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func mustParse(t *testing.T, text string) *manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
