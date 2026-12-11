# belay

A small Go CLI that links a dotfiles repo into place, replacing GNU Stow. The repo's folder structure decides what gets linked and where: packages are top-level directories, `dot-` entries deploy into home with `dot-` renamed to `.`, and directories shared by two or more packages are created real so each package can keep its own entries there.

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

Personal packages live one level down inside the personal directory (`personal/` by default) and behave exactly like the others. They only deploy with `-P` or when named on the command line, but they still count when deciding which directories are shared.

## Folding

The layout is decided from the repo, across all packages (default and personal), never from what already exists in `$HOME`. A target directory is created real, with its contents linked individually, when any of these holds:

- it is home, or an ancestor of a home-level entry (home is always real);
- entries from two or more packages land in it or below it;
- it is marked shared: a `.belay-shared` file in the source directory, a `shared` config entry naming the package (every directory in it becomes real, like `stow --no-folding`), or a `shared` entry naming a `~/path` target directory;
- it is an ancestor of a real directory;
- a descendant needs `dot-` renaming (a whole-directory link would expose the `dot-` name).

Every other directory is linked whole at its highest non-real level, and files whose parent is real are linked individually. Because unselected packages count too, `belay nvim` and `belay --personal` always produce the same layout.

## Config

`belay.toml` is optional:

```toml
personal = "personal"   # default "personal"
shared = ["ssh", "~/.local/bin"]
skip = ["*.swp"]        # extra junk patterns
```

Unknown keys are errors, as is a `shared` entry that names no package and no planned target directory. Built-in junk (`__pycache__/`, `*.pyc`, `.DS_Store`, `.belay-shared`) is always skipped inside deployed trees.

## Usage

```
belay [flags] [PACKAGE...]

  -C, --dir DIR       repo root (default: the belay.toml or git root found by walking up)
      --home DIR      target home (default: $HOME)
  -P, --personal      also deploy personal packages
  -n, --check         dry run: print the plan; exit 1 if anything would change
      --no-prune      do not remove stale links
  -q, --quiet         only print changes and errors
      --version       print the version
```

Positional names restrict the run to those packages; unknown names are errors.

Output is one line per action: `+` create, `~` relink or migrate, `-` prune, `!` conflict.

Exit codes: `0` ok or in sync, `1` changes pending (`--check` only), `2` conflicts or errors.

## Safety rules

- A link is "ours" only if it is a symlink whose target resolves lexically inside the repo root. Foreign links and real files are conflicts: reported, never touched.
- Pruning only scans real directories the plan manages (home non-recursively). Only our symlinks that the full plan would not place are removed, so dangling links and links into non-package repo paths go away while other packages' links survive a subset run.
- An old folded directory symlink where a real directory is now wanted is migrated to a real directory and per-file links.
- A real directory holding only our matching links (and empty directories) where a whole-directory link is now wanted is replaced by the link; anything else is a conflict.
- Links are relative, so a moved repo keeps working.
- Runs are idempotent: a second run reports nothing to do.

## Development

```sh
just build   # bin/belay
just test
just check   # gofmt, vet, race tests
```
