#!/bin/sh
# Garante que deploy/compose/.env tenha todos os segredos locais.
# Idempotente: só acrescenta o que falta, nunca troca valores existentes.
set -eu
file="${1:-deploy/compose/.env}"
umask 077
touch "$file"
add() {
  grep -q "^$1=" "$file" || printf '%s=%s\n' "$1" "$2" >> "$file"
}
add AGENT_KEY "$(openssl rand -hex 32)"
add RELAY_API_TOKEN "$(openssl rand -hex 32)"
add PG_PASSWORD "$(openssl rand -hex 16)"
add SESSION_SECRET "$(openssl rand -hex 32)"
add OIDC_CLIENT_SECRET "$(openssl rand -hex 24)"
add OPENBAO_TOKEN "$(openssl rand -hex 16)"
add OPENBAO_SEAL_KEY "$(openssl rand -hex 32)"
