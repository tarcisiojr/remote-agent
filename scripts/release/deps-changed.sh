#!/bin/sh
# Sai com 0 se as dependências, a varredura ou as exceções dela mudaram desde
# BASE. Na dúvida (base vazia ou desconhecida), também. Uso: deps-changed.sh BASE
set -eu
[ -n "$1" ] || exit 0
files="$(git diff --name-only "$1...HEAD" 2>/dev/null)" || exit 0
echo "$files" | grep -qE '(^|/)(go\.mod|go\.sum|package\.json|pnpm-lock\.yaml|\.trivyignore\.yaml)$|^scripts/release/(scan|tool|deps-changed)\.sh$|^scripts/release/tools\.Dockerfile$'
