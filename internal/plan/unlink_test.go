package plan_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sfrieds3/belay/internal/manageddir"
	"github.com/sfrieds3/belay/internal/manifest"
	"github.com/sfrieds3/belay/internal/plan"
)

func TestUnlinkRemovesOnlyMarkedEmptyDirectories(t *testing.T) {
	repo, home := setup(t)
	for _, path := range []string{"dot-new/deep/item", "dot-existing/deep/item"} {
		write(t, filepath.Join(repo, "demo", path), "source")
	}
	mkdir(t, filepath.Join(home, ".existing"))
	cfg, err := manifest.Parse(`shared = ["demo"]`)
	if err != nil {
		t.Fatal(err)
	}
	opts := plan.Options{Repos: []plan.RepoSpec{{Root: repo, Config: cfg}}, Home: home, Packages: []string{"demo"}}
	p, err := plan.Build(opts)
	if err != nil {
		t.Fatal(err)
	}
	run(t, p, repo)
	p, err = plan.Unlink(opts)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"unlink ~/.existing/deep/item", "unlink ~/.new/deep/item"}
	// Unlink also works on filesystems without directory xattrs.
	probe := filepath.Join(home, "probe")
	mkdir(t, probe)
	manageddir.Mark(probe)
	if manageddir.IsMarked(probe) {
		want = append(want, "rmdir ~/.new/deep", "rmdir ~/.new", "rmdir ~/.existing/deep")
	}
	if got := names(p, home); !slices.Equal(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
	run(t, p, repo)
	if _, err := os.Stat(filepath.Join(home, ".existing")); err != nil {
		t.Fatalf("pre-existing directory was removed: %v", err)
	}
	p, err = plan.Unlink(opts)
	if err != nil || len(p.Actions) != 0 {
		t.Fatalf("second unlink = %v, %v; want no actions", p, err)
	}
}

func TestUnlinkUsesObservedOwnershipAcrossRepoSets(t *testing.T) {
	repo, home := setup(t)
	other := filepath.Join(filepath.Dir(repo), "other-repo")
	write(t, filepath.Join(repo, "demo", "dot-app", "a"), "a")
	write(t, filepath.Join(other, "other", "dot-app", "b"), "b")
	single := plan.Options{Repos: []plan.RepoSpec{{Root: repo}}, Home: home, Packages: []string{"demo"}}
	multi := single
	multi.Repos = append(append([]plan.RepoSpec(nil), single.Repos...), plan.RepoSpec{Root: other})
	p, err := plan.Build(single)
	if err != nil {
		t.Fatal(err)
	}
	run(t, p, repo)
	p, err = plan.Unlink(multi)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(p, home); !slices.Equal(got, []string{"unlink ~/.app"}) {
		t.Fatalf("folded unlink actions = %v", got)
	}
	run(t, p, repo, other)
	multi.Packages = nil
	p, err = plan.Build(multi)
	if err != nil {
		t.Fatal(err)
	}
	run(t, p, repo, other)
	symlink(t, filepath.Join(repo, "demo", "dot-app", "gone"), filepath.Join(home, ".app", "gone"))
	p, err = plan.Unlink(single)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"unlink ~/.app/a", "unlink ~/.app/gone"}
	if got := names(p, home); !slices.Equal(got, want) {
		t.Fatalf("unfolded unlink actions = %v, want %v", got, want)
	}
	run(t, p, repo)
	if _, err := os.Readlink(filepath.Join(home, ".app", "b")); err != nil {
		t.Fatalf("other repo's link must stay: %v", err)
	}
}

func TestUnlinkNeverFollowsSymlinkedParents(t *testing.T) {
	repo, home := setup(t)
	source := filepath.Join(repo, "demo", "dot-app", "item")
	write(t, source, "source")
	outside := filepath.Join(filepath.Dir(repo), "outside")
	item := filepath.Join(outside, "item")
	symlink(t, source, item)
	symlink(t, outside, filepath.Join(home, ".app"))
	p, err := plan.Unlink(plan.Options{Repos: []plan.RepoSpec{{Root: repo}}, Home: home, Packages: []string{"demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(p, home); !slices.Equal(got, []string{"conflict ~/.app"}) {
		t.Fatalf("actions = %v", got)
	}
	run(t, p, repo)
	if _, err := os.Readlink(item); err != nil {
		t.Fatalf("outside link was removed: %v", err)
	}
}

func TestUnlinkPreservesUnrelatedConfigLinksAndRealFiles(t *testing.T) {
	repo, home := setup(t)
	pkg := filepath.Join(repo, "work", "demo")
	source := filepath.Join(pkg, "dot-a")
	write(t, source, "a")
	write(t, filepath.Join(pkg, "dot-b"), "b")
	cfg, err := manifest.Parse(`
[links]
"~/.default" = "work/demo/dot-a"
[optional.work.links]
"~/.external" = "~/outside"
"~/.group" = "work/demo/dot-a"
`)
	if err != nil {
		t.Fatal(err)
	}
	symlink(t, source, filepath.Join(home, ".a"))
	symlink(t, source, filepath.Join(home, ".default"))
	symlink(t, source, filepath.Join(home, ".group"))
	symlink(t, filepath.Join(home, "outside"), filepath.Join(home, ".external"))
	write(t, filepath.Join(home, ".b"), "home data")
	p, err := plan.Unlink(plan.Options{Repos: []plan.RepoSpec{{Root: repo, Config: cfg}}, Home: home, Packages: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(p, home); !slices.Equal(got, []string{"unlink ~/.a", "conflict ~/.b", "unlink ~/.group"}) {
		t.Fatalf("actions = %v", got)
	}
	run(t, p, repo)
	for _, path := range []string{".default", ".external"} {
		if _, err := os.Readlink(filepath.Join(home, path)); err != nil {
			t.Fatalf("unselected or foreign link %s was touched: %v", path, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(home, ".b")); err != nil || string(data) != "home data" {
		t.Fatalf("real file was touched: %q, %v", data, err)
	}
}
