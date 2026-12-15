# belay

<img src=".github/belay-avatar.svg" width="144" height="144" alt="Mint climbing carabiner clipped to an orange rope">

[![CI](https://github.com/sfrieds3/belay/actions/workflows/ci.yml/badge.svg)](https://github.com/sfrieds3/belay/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/sfrieds3/belay)](https://github.com/sfrieds3/belay/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/sfrieds3/belay?logo=go)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

A small Go CLI that links one or more dotfiles repos into place, replacing GNU Stow. The repo's folder structure decides what gets linked and where: packages are top-level directories, `dot-` entries deploy into home with `dot-` renamed to `.`, and directories shared by two or more packages are created real so each package can keep its own entries there.

Why: no manifest of every link, no folding surprises, scoped pruning, relative symlinks that survive moving the repo, and JSON-free, scriptable exit codes.

## Packages

A package is a top-level directory (not hidden) that contains at least one `dot-*` entry. Only those top-level `dot-*` entries deploy; everything else at the package root (`README.md`, tests, `.gitignore`, markers) is ignored.

```
demo/
  dot-config/
    demo/
      init.conf
  dot-bashrc
example/
  dot-config/
    example/
      config.toml
```

`demo/dot-config/demo/init.conf` becomes `~/.config/demo/init.conf`, and `demo/dot-bashrc` becomes `~/.bashrc`. Naming applies at every depth: any `dot-foo` component becomes `.foo`.

A `##` selector picks one variant per machine, and the selector is stripped before the name deploys: `dot-gitconfig##os.darwin` is `~/.gitconfig` on macOS, `dot-gitconfig##host.box` is `~/.gitconfig` where the hostname is `box`, and a plain `dot-gitconfig` is the fallback. Host beats OS beats the plain name; a name whose variants all fail to match deploys nothing. `os.NAME` matches `runtime.GOOS` (`darwin`, `linux`, ...) and `host.NAME` matches `os.Hostname()` exactly, so both are case-sensitive. Any other selector is an error, and a name with no selector is unaffected.

Optional groups hold packages one level down inside a group directory declared in the config (`[optional.NAME]`, directory `NAME` by default). Their packages behave exactly like the others and count when deciding which directories are shared, but they only deploy when selected explicitly or when a `when` condition adds them to the default selection.

Package names cannot be `links` or start with `optional.`; those names are reserved for config links. An optional group cannot be named `all`, which selects every group in `--with all`.

## Folding

The layout is decided from the repo, across all packages (default and optional groups), never from what already exists in `$HOME`. A target directory is created real, with its contents linked individually, when any of these holds:

- it is home, or an ancestor of a home-level entry (home is always real);
- entries from two or more packages (from any repo) land in it or below it;
- it is marked shared: a `.belay-shared` file in the source directory, a `shared` config entry naming the package (every directory in it becomes real, like `stow --no-folding`), or a `shared` entry naming a `~/path` target directory;
- it is an ancestor of a real directory;
- it is an ancestor of an explicit config link target (see below);
- a descendant needs `dot-` renaming (a whole-directory link would expose the `dot-` name);
- it holds a `##` alternate, even one that did not match (a whole-directory link would expose the variant names).

Every other directory is linked whole at its highest non-real level, and files whose parent is real are linked individually. Because unselected packages count too, `belay nvim` and `belay -w work` always produce the same layout.

## Config

`.belay/config.toml` at the repo root is optional:

```toml
shared = ["ssh", "~/.local/bin"]
skip = ["*.swp"]        # extra junk patterns

[links]                # explicit placements, target -> source
"~/.tool.conf" = "extras/tool.conf"
"/etc/demo.conf" = "/srv/demo.conf"

[optional.work]        # a group of packages
dir = "personal"       # repo-relative, default the group name

[optional.work.links]  # deployed with the group
"~/.work.conf" = "work.conf"

[optional.mac]
when = { os = "darwin" }

[profiles.work]        # named selection, applied when the profile is active
with = ["work"]        # optional groups to deploy
packages = ["nvim"]    # replaces the default selection; with still adds groups
```

An optional group's `when` table can specify `os` (Go's `GOOS`, e.g. `darwin` or `linux`), `hostname` (as reported by `hostname`), or both. Values match exactly and, when both are set, both must match. A matching group joins the default selection; positional names or a profile's `packages` replace that selection. You can still deploy any group by name, with `-w GROUP` or `--with all`, or through a profile's `with`, regardless of its condition. Nonmatching groups still count for folding and duplicate-target checks, and a change in matching does not prune their existing links.

Link targets are `~/...` or absolute. Sources are `~/...` (relative to the target home), absolute, or repo-relative. The parent directory of every link target is created real, so a link is never buried inside a whole-directory package link, and a config link counts for folding even when its group is not selected. Top-level `[links]` deploy with the default selection, but not when positional names or profile `packages` replace it; a group's `links` deploy whenever that group is selected, including automatically. A target may belong to only one owner: a duplicate across `[links]`, groups, or packages is an error naming both.

A config link whose source is missing is reported as `? TARGET (source missing: SOURCE)` and changes nothing (not an error, and not a pending change). An existing symlink at the target that points elsewhere is relinked, even a foreign one; a real file or directory is a conflict and is left untouched. Links with a source inside the repo are stored relative, others absolute. Belay is stateless: removing an outside-repo link from the config simply stops managing it (nothing is pruned, since pruning only removes repo-pointing symlinks; a source inside another repo of the run counts as repo-pointing).

Unknown keys are errors, as is a `shared` entry that names no package and no planned target directory. Built-in junk (`__pycache__/`, `*.pyc`, `.DS_Store`, `.belay-shared`) is always skipped inside deployed trees.

A local config at `$XDG_CONFIG_HOME/belay/config.toml` (falling back to `$HOME/.config/belay/config.toml`, on every platform) merges on top of each repo config: `shared` and `skip` concatenate, `[optional.NAME]` merges per name with the local `dir` winning and a local `when` replacing the whole condition (`when = {}` disables auto-selection), and `links` (top-level and per group) merge per target with the local source winning. It also holds the machine-wide settings:

```toml
repos = ["~/dotfiles", "~/code/work-dotfiles"]  # repos to run by default
profile = "work"                                # active profile

[profiles.work]         # a profile may choose the repos as well
repos = ["~/dotfiles"]

[projects."~/dotfiles"] # overrides scoped to one repo, merged last
shared = ["ssh"]

[projects."~/dotfiles".links]
"~/.local/bin/tdo" = "~/code/tdo/src/bin.mjs"
```

`repo = "~/path"` is the older single-repo key: it resolves the repo root when `-C` is absent and no `.belay/config.toml` is found walking up. Missing config files are fine; unknown keys are errors that name the file.

## Multiple repos

`repos` (or repeated `-C`) runs several dotfiles repos in one combined plan. They are folded together as a single layout, so two repos can both contribute to `~/.config/nvim`: the directory becomes real and each repo's files are linked inside it. A target still belongs to one owner; two repos claiming the same file is a duplicate-target error naming both.

Ownership is by repo root: a link is belay's when it points into any repo of the run. A run that only knows one repo never prunes another repo's links, and a combined run prunes a link only when no repo in the run still plans it.

Folding covers exactly the repos in the run. Switching repo sets (for example a profile that lists only one of them, or a bare `-C`) can therefore turn a previously folded directory into a real-directory conflict: `~/.config` was made real by A+B, and A alone now wants it as one link. Keep a stable repo set per machine, or check with `belay -n` before switching. Shared entries are also global within the run: a package name in one repo's `shared` makes every same-named package directory real.

Machine-specific links are expected to differ. A `[links]` entry whose source is missing is reported and skipped, and `[projects."PATH"]` can override a target's source per machine without touching the repo config.

## Adding one file

`belay add PATH PACKAGE` brings a single existing file or directory under management: it moves PATH from home into the package with `dot-` renaming applied (`~/.foo` becomes `PACKAGE/dot-foo`, `~/.config/foo` becomes `PACKAGE/dot-config/foo`), then deploys that package so PATH is linked back.

```sh
belay add -n ~/.config/demo demo   # preview: prints the plan, moves nothing
belay add ~/.config/demo demo
```

- PATH must be a real file or directory inside home whose first component is a dot entry, reached without symlinks. It must not already exist in the package (use `--adopt` to merge into an existing source), and a directory must not contain belay's links, relative symlinks pointing out of it (they would dangle after the move), or `dot-` names.
- PACKAGE is created as a top-level directory when no repo has it. With several repos, an existing package picks its repo; a new one needs `-C`.
- The move is planned before it happens: the package is deployed like `belay PACKAGE` (without pruning), and if that plan has any conflict nothing moves. A common one is a new lone package under `~/.config`, which would link `~/.config` whole while it is a real directory; add `shared = ["~/.config"]` to the repo config and retry.
- Flags: `-C`, `--home`, `-p`, `--local-config`, `--no-local`, `-n`, `-q`, and `--color`, as for a normal run. They may follow PATH and PACKAGE.
- Exit codes match a normal run: `0` added, `1` would add (`-n`), `2` errors or conflicts.

## Unlinking packages

`belay unlink` removes installed links for the named packages or optional groups without deleting any repo files. It finds both whole-directory links and individual links in shared directories; it never follows a directory symlink to remove links inside it.

```sh
belay unlink -n demo work    # preview package demo and optional group work
belay unlink demo work
```

- Name at least one package or group. `-C` and `--profile` scope the repos as usual, but profile package lists, profile `with` entries, and automatic `when` matches do not add anything to the unlink selection. `--with`, `--adopt`, and `--no-prune` do not apply to unlink.
- Links for other packages and groups are left alone. Real files and foreign symlinks are never removed. Naming a group can remove its explicit links if they still point at the configured source inside a repo in the run; it does not remove external-source links or top-level `[links]`.
- An empty directory can be removed only if belay marked it when it created it. Pre-existing directories and directories from older deployments without that mark are left alone, even if empty. If the filesystem cannot store the mark, belay leaves the directory in place.
- `-n` and `--json` work as for deployment. Exit codes: `0` success or nothing to remove, `1` removals pending (`-n`), `2` conflicts or errors.

## Adopting existing files

`belay --adopt` turns a conflict into a migration: when a planned link target already exists as a real file or directory, belay moves it into the repo at the link's source path and then creates the link. This is stow's `--adopt`, useful for bringing a machine's existing config under management.

- Only real files and directories are adopted. Symlinks are never adopted: belay's own links are relinked or migrated as usual, and foreign symlinks stay conflicts.
- A file target replaces the source file. A whole-directory link target is merged into the source directory, and on a name collision the target's version wins: the home copy replaces the repo copy, because the repo copy is versioned and recoverable while the home copy is not. Repo-only files are kept. Belay's own links inside the target (symlinks into a repo of the run, for example left behind when a shared directory stops being shared) are dropped, not merged, so they never overwrite the repo files they point at. A type mismatch (a file where the repo has a directory) aborts before anything moves.
- `--adopt --check` prints the adopt actions with `>` and changes nothing.
- Adopting writes into the repo, so review and commit the result (`git status` in the repo shows the adopted files).

## Usage

```
belay [flags] [PACKAGE|GROUP...]
belay status [flags] [PACKAGE|GROUP...]
belay unlink [flags] PACKAGE|GROUP...
belay add [flags] PATH PACKAGE
belay completion (zsh|bash|fish)

  -C, --dir DIR            repo root to run (repeatable; default: the repos in
                           the local config, else the .belay/config.toml or git
                           root found by walking up)
      --home DIR           target home (default: $HOME)
  -w, --with GROUP         deploy an optional group (repeatable; all = every
                           group)
  -p, --profile NAME       active profile (default: the local config's profile)
      --local-config FILE  local config (default:
                           $XDG_CONFIG_HOME/belay/config.toml)
      --no-local           skip the local config
  -n, --check              dry run: print the plan; exit 1 if anything would
                           change
      --no-prune           do not remove stale links
      --adopt              adopt existing real files and directories into the
                           repo instead of conflicting
  -q, --quiet              only print changes and errors
      --json               print the deploy or unlink plan/result as JSON
      --names              print package and group names (for completion)
      --color WHEN         color output: auto, always, never (default auto)
      --version            print the version
```

Positional names or profile `packages` replace the default selection. Groups from `--with` or a profile’s `with` list are added whether the selection is default or explicit. For example, `belay -w work nvim` selects `nvim` and the `work` group, not the other default packages. Unknown names are errors. Use `belay -- unlink` to deploy a package named `unlink`.

Output is one line per action: `+` create, `~` relink or migrate, `>` adopt, `-` remove, `!` conflict, `?` missing source (no-op). On a terminal the markers are colored (green create, yellow relink, cyan adopt, magenta remove, red conflict, dim missing) and the detail in parentheses is dimmed; `--color always` or `never` overrides the detection, and `NO_COLOR` or `TERM=dumb` disables auto color.

Exit codes: `0` ok or in sync, `1` changes pending (`--check`), `2` conflicts or errors. See below for `status`.

### Machine-readable output

Use `belay --check --json` to preview changes without writing files, or `belay --json` to apply them and report the result. `belay unlink --json` uses the same report, with or without `--check`. Each writes one JSON object to stdout:

```json
{
  "mode": "check",
  "actions": [{"type": "create", "target": "/home/demo/.vimrc", "source": "/home/demo/dotfiles/vim/dot-vimrc", "detail": ""}],
  "summary": {"changes": 1, "applied": 0, "conflicts": 0, "errors": 0},
  "errors": []
}
```

`mode` is `check` or `apply`. `actions` is the ordered plan in both modes, not a list of successful operations. Each action has a `type` (`create`, `relink`, `migrate`, `replace`, `adopt`, `prune`, `unlink`, `rmdir`, `conflict`, or `missing`), an absolute `target`, an absolute `source` when applicable, and a human-readable `detail`. An inapplicable source or detail is an empty string.

`summary.changes` counts planned change actions, excluding conflicts and missing-source no-ops. `summary.applied` counts change actions that completed successfully (always zero with `--check`). `summary.conflicts` counts planned conflicts; `summary.errors` counts apply failures, whose messages appear in the top-level `errors` array. Empty arrays are `[]`. Exit codes are unchanged: check mode returns `1` for pending changes, and either mode can return `2` with a valid report. If arguments, configuration, or planning fail before a report can be produced, belay writes the diagnostic to stderr instead.

`--quiet` and `--color` do not alter the JSON. `--json` is not supported with `status`, `--names`, or `--version`.

## Inspecting a deployment

`belay status` is read-only. It lists installed links by repo and package (including `[links]` and optional-group links) and shows what would need to change to match the selected deployment. Use it to preview a different repo set or profile:

```sh
belay status -C ~/dotfiles -C ~/work-dotfiles --profile work
```

The inventory covers every package of the supplied repos, including packages not selected by the profile or positional names. A healthy unselected link is not drift. Status checks direct entries in home and in directories from the computed layout, without descending through symlinks under home. It reports foreign links in those layout directories and at planned paths, not unrelated symlinks directly in home. Outside home it checks only explicit config link targets. Links into repos omitted from the run are foreign; healthy foreign links are informational unless they block the plan.

The action list uses the same repo, profile, package, and group selection as deployment, and respects `--no-prune`. `--adopt` does not hide conflicts in status, and `--quiet` hides healthy managed links and the summary. Exit codes: `0` in sync, `1` drift, dangling links, or missing config sources, `2` conflicts or errors. To deploy a package named `status`, use `belay -- status`.

## Completion

`belay completion SHELL` prints a completion script for `zsh`, `bash`, or `fish`. The scripts complete flags, subcommands, and package and group names from the repos resolved by `belay --names` (or `belay unlink --names`).

```sh
# zsh: on the fpath after compinit
belay completion zsh > "${fpath[1]}/_belay"
# bash
belay completion bash > /etc/bash_completion.d/belay
# fish
belay completion fish > ~/.config/fish/completions/belay.fish
```

## Safety rules

- A link is "ours" only if it is a symlink whose target resolves lexically inside one of the run's repo roots. Foreign links and real files are conflicts: reported, never touched.
- Pruning only scans real directories the plan manages (home non-recursively). Only our symlinks that the full plan would not place are removed, so dangling links and links into non-package repo paths go away while other packages' links survive a subset run.
- An old folded directory symlink where a real directory is now wanted is migrated to a real directory and per-file links.
- When the plan wants a whole-directory link instead of a real directory, belay can re-fold it if it contains only directories and managed links. Links at planned paths must match. Stale links at unplanned paths can be removed as part of re-folding, but `--no-prune` leaves them in place and reports a conflict.
- Links are relative when the source is inside any repo of the run, so a moved repo keeps working; config links to outside sources are absolute.
- Runs are idempotent: a second run reports nothing to do.

## Development

```sh
just build   # bin/belay
just test
just check   # gofmt, vet, race tests
```
