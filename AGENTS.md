# belay

Go CLI that links dotfiles repos into place. `internal/manifest` parses config,
`internal/plan` builds the folded layout and actions, `internal/apply` executes
them, and `cmd/belay` is the CLI.

## Build and check

- `just build` builds `bin/belay`; `just install` puts it on `PATH`.
- `just check` runs gofmt, vet, and the race tests. Run it before claiming a
  change works.
- Flag or config changes usually need three places kept in step: the usage text
  and README, the completion scripts in `cmd/belay`, and tests.

## Invariants

- The plan is stateless: derive everything from the repos and the filesystem,
  never from a state file.
- A link is ours only when it resolves lexically inside one of the run's repo
  roots. Never touch a real file/directory or a foreign symlink; report a
  conflict.
- Folding is computed across every package of every repo in the run, selected
  or not, so a subset run (`belay nvim`) produces the same layout as a full run
  of the same repo set. Different repo sets can fold differently.
- A `##` alternate selects by machine (host > os > plain), never by package
  selection, so folding stays deterministic. A directory holding any alternate
  is always real, even when no variant matches.
- A target has one owner. Duplicate targets are errors that name both owners.
- Pruning only removes our links that the full plan would not place, so a
  single-repo run never prunes another repo's links.

## Helping users configure

`skills/belay/SKILL.md` covers the config model and common recipes. Load it when
a user asks how to configure belay, wants a package/link/repo added, or is
confused about what would deploy. Always show `belay -n` output before changing
a user's dotfiles or local config.
