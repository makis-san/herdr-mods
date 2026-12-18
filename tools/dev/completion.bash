_dev_project_complete() {
  local cur=${COMP_WORDS[COMP_CWORD]} name
  COMPREPLY=()
  if (( COMP_CWORD == 1 )); then
    mapfile -t COMPREPLY < <(compgen -W 'tui clone init add list start stop restart logs show shell path new forget clean doctor' -- "$cur")
  elif [[ ${COMP_WORDS[COMP_CWORD-1]} == --from ]] ||
       { (( COMP_CWORD == 2 )) && [[ ${COMP_WORDS[1]} =~ ^(start|stop|restart|logs|show|shell|path|forget|doctor)$ ]]; }; then
    while IFS= read -r name; do
      [[ $name == "$cur"* ]] && COMPREPLY+=("$name")
    done < <(command dev list --names)
    [[ ${COMP_WORDS[1]} == start ]] && compopt -o plusdirs
  fi
  return 0
}
complete -o default -F _dev_project_complete dev
