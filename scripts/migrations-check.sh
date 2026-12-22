#!/bin/sh
# Reprova se uma migração do banco que já existia mudou, trocou de nome ou sumiu:
# quem já a aplicou ficaria com um banco diferente. Só se acrescentam migrações.
# Uso: migrations-check.sh [BASE]
#
# Sem BASE, compara com o ponto em que o HEAD saiu da origin/main. Precisa do
# histórico: num checkout raso, falha em vez de aprovar sem conferir.
set -eu
dir=internal/controlplane/pgstore/migrations
base="${1:-}"
case "$base" in
  *[!0]*) ;;
  *) # vazia, ou só zeros: o GitHub não tem um commit anterior a informar
    base="$(git merge-base origin/main HEAD)" || { echo "migrações: não achei a origin/main no histórico (checkout raso?)" >&2; exit 2; } ;;
esac
git cat-file -e "$base^{commit}" 2>/dev/null || { echo "migrações: o commit $base não está no histórico (checkout raso?)" >&2; exit 2; }

changed="$(git -c core.quotePath=off diff --no-renames --name-status --diff-filter=a "$base" HEAD -- ":(top)$dir")"
[ -n "$changed" ] || { echo "migrações: nenhuma existente mudou desde $base"; exit 0; }
cat >&2 <<EOF
migrações já presentes na main não podem mudar (M), nem sumir ou trocar de nome (D):
$changed
Desfaça a mudança e crie uma migração nova: docs/development/organizacao-do-codigo.md#migrações-do-banco
EOF
exit 1
