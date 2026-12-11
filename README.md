# belay

A small Go CLI that links a dotfiles repo into place from an explicit manifest, replacing GNU Stow. Stow infers what to link by walking package trees and folding directories; belay reads `belay.toml` and does exactly what it says, with conflicts reported instead of overwritten.

Why: explicit groups and profiles, per-file links (no folding surprises), scoped pruning, relative symlinks that survive moving the repo, and JSON-free, scriptable exit codes.

## Manifest

```toml
# Basename globs applied while expanding every [files] source.
skip = ["README*", "tests", ".DS_Store", "__pycache__", "*.pyc"]

[groups.nvim]
link = { "~/.config/nvim" = "nvim/dot-config/nvim" }

[groups.pi]
files = { "~/.pi/agent" = "pi-agent/dot-pi/agent" }
link  = { "~/.pi/agent/skills" = "pi-skills/dot-pi/agent/skills" }

[profiles.personal.groups.git]
link = { "~/.gitconfig" = "git/dot-gitconfig" }
```

- `link`: the target becomes one symlink to the source (file or directory).
- `files`: the target is a real directory; every file below the source gets its own symlink at the mirrored path, and intermediate directories are created real. Skip patterns match each path component's basename. A per-group `skip` extends the global list.
- `[profiles.NAME]` adds groups on top of the defaults; `--only` restricts a run to named groups.
- Sources are repo-relative and must exist.
- A `link` target inside a `files` tree is carved out of that tree. Two entries claiming the same target is a manifest error.

## Usage

```
belay [flags]

  -C, --dir DIR        repo root (default: directory containing belay.toml,
                       found by walking up from the current directory)
  -c, --config FILE    manifest (default: <dir>/belay.toml)
      --home DIR       target home (default: $HOME); "~" in targets expands here
  -p, --profile NAME   also apply [profiles.NAME] (repeatable)
      --only NAME      restrict to named groups (repeatable)
  -n, --check          dry run: print the plan; exit 1 if anything would change
      --no-prune       do not remove stale links
  -q, --quiet          only print changes and errors
      --version        print the version
```

Output is one line per action: `+` create, `~` relink or migrate, `-` prune, `!` conflict.

Exit codes: `0` ok or in sync, `1` changes pending (`--check` only), `2` conflicts or errors.

## Safety rules

- A link is "ours" only if it is a symlink whose target resolves lexically inside the repo root.
- Real files and directories, and foreign symlinks, are conflicts: reported and never touched.
- Pruning is scoped to `files` target trees (recursive) and the parent directory of each `link` target (non-recursive). Only our symlinks that are dangling or no longer planned are removed.
- An old folded directory symlink at a `files` target is migrated to a real directory and per-file links.
- Links are relative, so a moved repo keeps working.
- Runs are idempotent: a second run reports nothing to do.

## Development

```sh
just build   # bin/belay
just test
just check   # gofmt, vet, race tests
```
