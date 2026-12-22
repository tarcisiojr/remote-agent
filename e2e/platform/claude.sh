#!/bin/bash
# O Claude Code de mentira: só guarda a conversa, no lugar e com as opções do de
# verdade, para o agentd retomá-la depois de uma suspensão.
for option; do
  case $option in
    --session-id=* | --resume=*) conversation=${option#*=} ;;
  esac
done
file=${CLAUDE_CONFIG_DIR:-$HOME/.claude}/projects/e2e/$conversation.jsonl
mkdir -p "$(dirname "$file")"
[ ! -s "$file" ] || sed 's/^/antes: /' "$file"
while IFS= read -r -p 'claude> ' line; do
  printf '%s\n' "${line%"${line##*[![:space:]]}"}" >> "$file" && echo "anotado"
done
