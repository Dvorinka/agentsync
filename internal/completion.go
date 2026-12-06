package internal

import "fmt"

// Completion returns a shell completion script for bash, zsh, or fish.
func Completion(shell string) (string, error) {
	switch shell {
	case "bash":
		return `_agentsync() {
  local cur prev
  cur="${COMP_WORDS[COMP_CWORD]}"
  prev="${COMP_WORDS[COMP_CWORD-1]}"
  if [ "$COMP_CWORD" -eq 1 ]; then
    COMPREPLY=($(compgen -W "doctor check apply repo threads mcp-proxy completion version help" -- "$cur"))
    return 0
  fi
  case "$prev" in
    --home|--skills-dir|--memory-dir|--bin-dir|--root|--db|--manifest)
      COMPREPLY=($(compgen -f -- "$cur")); return 0 ;;
    completion)
      COMPREPLY=($(compgen -W "bash zsh fish" -- "$cur")); return 0 ;;
  esac
  COMPREPLY=($(compgen -W "--json --strict --fix --root --home --skills-dir --memory-dir --bin-dir --db --days --manifest --dry-run --help" -- "$cur"))
}
complete -F _agentsync agentsync
`, nil
	case "zsh":
		return `#compdef agentsync
_agentsync() {
  local -a cmds=(doctor check apply repo threads mcp-proxy completion version help)
  if (( CURRENT == 2 )); then
    _describe 'command' cmds
    return
  fi
  _arguments \
    '--json[structured JSON output]' \
    '--strict[treat warnings as exit 1]' \
    '--fix[apply safe repo fixes]' \
    '--root[repository root]:dir:_files -/' \
    '--home[home directory override]:dir:_files -/' \
    '--skills-dir[skills directory override]:dir:_files -/' \
    '--memory-dir[memory directory override]:dir:_files -/' \
    '--bin-dir[local bin directory override]:dir:_files -/' \
    '--db[T3 Code sqlite path]:file:_files' \
    '--manifest[harness manifest]:file:_files' \
    '--dry-run[preview apply]' \
    '--days[stale threshold days]:days:'
}
_agentsync "$@"
`, nil
	case "fish":
		return `complete -c agentsync -n '__fish_use_subcommand' -a 'doctor check apply repo threads mcp-proxy completion version help'
complete -c agentsync -l manifest -r -F -d 'harness manifest'
complete -c agentsync -l dry-run -d 'preview apply'
complete -c agentsync -l json -d 'structured JSON output'
complete -c agentsync -l strict -d 'treat warnings as exit 1'
complete -c agentsync -l fix -d 'apply safe repo fixes'
complete -c agentsync -l root -r -d 'repository root'
complete -c agentsync -l home -r -d 'home directory override'
complete -c agentsync -l skills-dir -r -d 'skills directory override'
complete -c agentsync -l memory-dir -r -d 'memory directory override'
complete -c agentsync -l bin-dir -r -d 'local bin directory override'
complete -c agentsync -l db -r -F -d 'T3 Code sqlite path'
complete -c agentsync -l days -r -d 'stale threshold days'
`, nil
	default:
		return "", fmt.Errorf("unknown shell %q — use bash, zsh, or fish", shell)
	}
}
