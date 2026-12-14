# belay fish completion.
#
# Install:
#   belay completion fish > ~/.config/fish/completions/belay.fish

function __belay_is_unlink
    set -l words (commandline -opc)
    test "$words[2]" = unlink
end

complete -c belay -s C -l dir -d 'repo root' -r -a '(__fish_complete_directories)'
complete -c belay -l home -d 'target home' -r -a '(__fish_complete_directories)'
complete -c belay -s w -l with -n 'not __belay_is_unlink' -d 'add an optional group to the selection' -r -a '(belay --names 2>/dev/null; echo all)'
complete -c belay -s p -l profile -d 'active profile' -r
complete -c belay -l local-config -d 'local config file' -r -F
complete -c belay -l no-local -d 'skip the local config'
complete -c belay -s n -l check -d 'dry run: print the plan'
complete -c belay -l no-prune -n 'not __belay_is_unlink' -d 'do not remove stale links'
complete -c belay -l adopt -n 'not __belay_is_unlink' -d 'adopt existing real files into the repo'
complete -c belay -s q -l quiet -d 'only print changes and errors'
complete -c belay -l json -n 'not __fish_seen_subcommand_from status completion' -d 'print the deploy or unlink plan/result as JSON'
complete -c belay -l names -d 'print package and group names'
complete -c belay -l color -d 'color output' -r -a 'auto always never'
complete -c belay -l version -d 'print the version'
complete -c belay -s h -l help -d 'show help'

function __belay_add_npos
    set -l words (commandline -opc)
    set -l n 0
    set -l skip 0
    for w in $words[3..-1]
        if test $skip -eq 1
            set skip 0
        else if contains -- $w -C --dir --home -p --profile --local-config --color
            set skip 1
        else if not string match -q -- '-*' $w
            set n (math $n + 1)
        end
    end
    echo $n
end

complete -c belay -f -n '__fish_use_subcommand' -a add -d 'move a file into a package and link it'
complete -c belay -f -n '__fish_use_subcommand' -a completion -d 'print a shell completion script'
complete -c belay -f -n '__fish_use_subcommand' -a status -d 'inspect deployed links without changing files'
complete -c belay -f -n '__fish_use_subcommand' -a unlink -d 'remove deployed package or group links'
complete -c belay -f -a 'zsh bash fish' -n '__fish_seen_subcommand_from completion'
complete -c belay -F -n '__fish_seen_subcommand_from add; and test (__belay_add_npos) -eq 0'
function __belay_wants_names
    if __belay_is_unlink; or __fish_seen_subcommand_from completion
        return 1
    end
    if __fish_seen_subcommand_from add
        test (__belay_add_npos) -ge 1
        return
    end
    return 0
end

complete -c belay -f -a '(belay --names 2>/dev/null)' -n __belay_wants_names
complete -c belay -f -a '(belay unlink --names 2>/dev/null)' -n __belay_is_unlink
