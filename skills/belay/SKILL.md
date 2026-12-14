---
name: belay
description: Help a user configure belay dotfiles deployment, including repo config in .belay/config.toml, the local config in ~/.config/belay/config.toml, multiple repos, profiles, per-repo scoping, shared directories, optional groups, and shell completion.
---

# belay

belay links dotfiles repos into `$HOME`. The repo layout decides most of it:
top-level dirs with `dot-*` entries are packages, and `dot-` becomes `.` at every
depth (`pkg/dot-config/nvim/init.lua` -> `~/.config/nvim/init.lua`).

## Where config lives

- **Repo config:** `<repo>/.belay/config.toml`, optional, committed.
- **Local config:** `$XDG_CONFIG_HOME/belay/config.toml` (usually
  `~/.config/belay/config.toml`), per machine, merges over every repo config.
- **Repo root resolution:** `-C DIR`, else the nearest `.belay/config.toml`
  walking up, else the local config's `repo` key, else the git root, else cwd.

Never invent a second config format. Repo settings go under `.belay/`, machine
settings in the local config.

## Inspect before changing

```sh
belay -n                     # dry run: the plan, exit 1 if anything would change
belay --check --color never  # same, scriptable
belay --names                # package and group names across the configured repos
belay -C DIR -n              # one repo only
```

Output markers: `+` create, `~` relink/migrate/replace, `-` prune, `!` conflict,
`?` missing source (skipped, not an error). Exit codes: 0 ok, 1 pending changes
under `--check`, 2 conflicts/errors.

## Common recipes

**Force a directory to stay real (per-file links):**

```toml
shared = ["ssh", "~/.local/bin"]  # a package name or a ~/target dir
```

or drop a `.belay-shared` file in the source directory. Without this, a directory
is linked whole when it can be. `shared` entries are global across the repos in a
run.

**Add a second repo (e.g. work dotfiles) in one command:**

```toml
# ~/.config/belay/config.toml
repos = ["~/dotfiles", "~/code/work-dotfiles"]
```

Then `belay` runs both as one folded plan, so both may contribute to
`~/.config/nvim`. `-C` is repeatable and overrides this list.

**Select a profile:** a profile is a named selection. The repo defines what it
means; the local config picks it.

```toml
# <repo>/.belay/config.toml
[profiles.work]
with = ["work"]       # optional groups
packages = ["nvim"]   # replaces the default selection
```

This selects `nvim` plus the `work` group, without selecting the other default packages.

```toml
# ~/.config/belay/config.toml
profile = "work"
# a profile may also choose the repos:
[profiles.work]
repos = ["~/dotfiles", "~/code/work-dotfiles"]
```

`belay --profile other` overrides the active profile.

**Override one machine:** scope local settings to a repo path. Project entries are
merged last and win on the same target.

```toml
[projects."~/dotfiles"]
shared = ["ssh"]

[projects."~/dotfiles".links]
"~/.local/bin/tdo" = "~/code/tdo/src/bin.mjs"
```

Links into external checkouts differ per machine; a missing source is skipped
(not an error), and a project-scoped entry can repoint the target.

**Optional groups:** `[optional.NAME]` (with `dir = "..."` when the directory differs) holds packages one level down. Use `when = { os = "darwin" }` or `when = { hostname = "box" }` to include the group by default on matching machines. If both keys are present, both must match exactly. Positional names and profile `packages` replace the default selection; `-w NAME`, `--with all`, naming the group/package, and profile `with` still work regardless of `when`. A local `when` replaces the whole repo condition; `when = {}` makes the group manual again.

**Explicit links:** `[links]` (target -> source) places a single link, whole dir
or file, at an exact path. The parent is created real, so it is never buried in a
package's whole-dir link. Group-scoped links go under `[optional.NAME.links]`.

**Bring one existing file under management:** `belay add PATH PACKAGE` moves a
file or directory from home into the package with `dot-` renaming
(`~/.config/foo` -> `PACKAGE/dot-config/foo`), creating the package if needed,
then links it back. Preview with `belay add -n PATH PACKAGE`. Nothing moves if
the package's plan has a conflict; when a lone package would link a parent like
`~/.config` whole, add `shared = ["~/.config"]` first. Use `--adopt` instead to
pull in many existing files at once.

## Guardrails

- Show the `-n` plan before writing to a user's home or editing their config.
- A real file or foreign symlink at a target is a conflict: belay will not
  touch it. Ask the user to move it aside.
- Unscoped local `[links]` are refused with multiple repos; move them under
  `[projects."PATH"]`.
- Completion: `belay completion zsh|bash|fish` (zsh autoloads `_belay` from
  `fpath`).
