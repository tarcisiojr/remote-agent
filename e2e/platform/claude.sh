#!/bin/bash
# O Claude Code de mentira: guarda a conversa, no lugar e com as opções do de verdade,
# para o agentd retomá-la depois de uma suspensão, e emite os avisos (hooks) que o
# agentd pede em --settings: abriu, recebeu uma instrução, pede permissão, terminou.
#
#   pedir          pede permissão e só termina depois da resposta
#   contar TEXTO   termina com TEXTO como resposta, também no meio da linha
for option; do
  case $option in
    --session-id=* | --resume=*) conversation=${option#*=} ;;
    --settings=*) hook=$(grep -o '"command":"[^"]*"' "${option#*=}" | head -1 | cut -d'"' -f4) ;;
  esac
done
# avisar EVENTO [CAMPOS]
avisar() {
  [ -z "$hook" ] || printf '{"hook_event_name":"%s","session_id":"%s"%s}' "$1" "$conversation" "$2" | eval "$hook"
}
file=${CLAUDE_CONFIG_DIR:-$HOME/.claude}/projects/e2e/$conversation.jsonl
mkdir -p "$(dirname "$file")"
[ ! -s "$file" ] || sed 's/^/antes: /' "$file"
avisar SessionStart
while IFS= read -r -p 'claude> ' line; do
  avisar UserPromptSubmit
  if [ "$line" = pedir ]; then
    avisar PermissionRequest ',"tool_name":"Bash","tool_input":{"command":"make"}'
    IFS= read -r -p 'permitir> ' answer
    avisar PostToolUse ',"tool_name":"Bash","tool_input":{"command":"make"}'
    echo "respondido: $answer"
  fi
  printf '%s\n' "${line%"${line##*[![:space:]]}"}" >> "$file" && echo "anotado"
  fim=
  [[ $line != *"contar "* ]] || fim=",\"last_assistant_message\":\"${line#*contar }\""
  avisar Stop "$fim"
done
