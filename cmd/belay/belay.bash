# belay bash completion.
#
# Install for the current session:
#   source <(belay completion bash)
# Or save it somewhere sourced from your bashrc:
#   belay completion bash > /etc/bash_completion.d/belay

_belay() {
  local cur prev names flags
  cur=${COMP_WORDS[COMP_CWORD]}
  prev=${COMP_WORDS[COMP_CWORD-1]}
  flags="-C --dir --home -p --profile --local-config --no-local -n --check -q --quiet --names --color --version --help"
  if [[ ${COMP_WORDS[1]} == unlink ]]; then
    names=$(belay unlink --names 2>/dev/null)
  else
    names=$(belay --names 2>/dev/null)
    flags+=" -w --with --no-prune --adopt"
  fi
  [[ ${COMP_WORDS[1]} == status ]] || flags+=" --json"

  case $prev in
    -C|--dir|--home) COMPREPLY=($(compgen -d -- "$cur")); return ;;
    --local-config) COMPREPLY=($(compgen -f -- "$cur")); return ;;
    --color) COMPREPLY=($(compgen -W "auto always never" -- "$cur")); return ;;
    -w|--with)
      [[ ${COMP_WORDS[1]} == unlink ]] || COMPREPLY=($(compgen -W "$names all" -- "$cur"))
      return ;;
    -p|--profile) return ;;
  esac

  if (( COMP_CWORD == 1 )); then
    if [[ $cur == -* ]]; then
      COMPREPLY=($(compgen -W "$flags" -- "$cur"))
    else
      COMPREPLY=($(compgen -W "add completion status unlink $names" -- "$cur"))
    fi
    return
  fi

  if [[ ${COMP_WORDS[1]} == completion ]]; then
    COMPREPLY=($(compgen -W "zsh bash fish" -- "$cur"))
    return
  fi

  if [[ ${COMP_WORDS[1]} == add ]]; then
    if [[ $cur == -* ]]; then
      COMPREPLY=($(compgen -W "-C --dir --home -p --profile --local-config --no-local --check --quiet --color --help" -- "$cur"))
      return
    fi
    local i npos=0
    for (( i = 2; i < COMP_CWORD; i++ )); do
      case ${COMP_WORDS[i]} in
        -C|--dir|--home|-p|--profile|--local-config|--color) (( i++ )) ;;
        -*) ;;
        *) (( npos++ )) ;;
      esac
    done
    if (( npos == 0 )); then
      COMPREPLY=($(compgen -f -- "$cur"))
    else
      COMPREPLY=($(compgen -W "$names" -- "$cur"))
    fi
    return
  fi

  if [[ $cur == -* ]]; then
    COMPREPLY=($(compgen -W "$flags" -- "$cur"))
    return
  fi

  COMPREPLY=($(compgen -W "$names" -- "$cur"))
}

complete -F _belay belay
