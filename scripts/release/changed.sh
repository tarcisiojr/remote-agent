#!/bin/sh
# Sai com 0 se mudou, desde BASE, algo que pede uma verificação demorada:
#   deps   as dependências, a varredura ou as exceções dela
#   chart  o que o make kube-check, o kube-upgrade-check e o kube-standby-check testam
# Na dúvida (base vazia ou desconhecida), também. Uso: changed.sh deps|chart BASE
set -eu
case "$1" in
  deps) paths='(^|/)(go\.mod|go\.sum|package\.json|pnpm-lock\.yaml|\.trivyignore\.yaml)$|^scripts/release/(scan|tool)\.sh$|^scripts/release/tools\.Dockerfile$' ;;
  chart) paths='^deploy/(helm|k8s|images)/|^deploy/compose/docker-compose\.yml$|^cmd/|^internal/(agentd/agent\.go|controlplane/(provider/|relayclient/|relayturn/|pgstore/(migrations/|turns|relayturns))|egress/|metrics/|relay/|standby/|tlsconf/)|^go\.(mod|sum)$|^\.dockerignore$|^\.github/workflows/kubernetes\.yml$' ;;
  *) echo "uso: changed.sh deps|chart BASE" >&2; exit 2 ;;
esac
[ -n "$2" ] || exit 0
files="$(git diff --name-only "$2...HEAD" 2>/dev/null)" || exit 0
echo "$files" | grep -qE "$paths|^scripts/release/changed\.sh$"
