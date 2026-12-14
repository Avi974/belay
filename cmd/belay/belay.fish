# belay fish completion.
#
# Install:
#   belay completion fish > ~/.config/fish/completions/belay.fish

complete -c belay -s C -l dir -d 'repo root' -r -a '(__fish_complete_directories)'
complete -c belay -l home -d 'target home' -r -a '(__fish_complete_directories)'
complete -c belay -s w -l with -d 'add an optional group to the selection' -r -a '(belay --names 2>/dev/null; echo all)'
complete -c belay -s p -l profile -d 'active profile' -r
complete -c belay -l local-config -d 'local config file' -r -F
complete -c belay -l no-local -d 'skip the local config'
complete -c belay -s n -l check -d 'dry run: print the plan'
complete -c belay -l no-prune -d 'do not remove stale links'
complete -c belay -l adopt -d 'adopt existing real files into the repo'
complete -c belay -s q -l quiet -d 'only print changes and errors'
complete -c belay -l json -n 'not __fish_seen_subcommand_from status completion' -d 'print the deployment plan or result as JSON'
complete -c belay -l names -d 'print package and group names'
complete -c belay -l color -d 'color output' -r -a 'auto always never'
complete -c belay -l version -d 'print the version'
complete -c belay -s h -l help -d 'show help'

complete -c belay -f -a completion -d 'print a shell completion script'
complete -c belay -f -a status -n '__fish_is_first_arg' -d 'inspect deployed links without changing files'
complete -c belay -f -a 'zsh bash fish' -n '__fish_seen_subcommand_from completion'
complete -c belay -f -a '(belay --names 2>/dev/null)'
