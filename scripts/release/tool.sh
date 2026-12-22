#!/bin/sh
# Mostra a imagem de uma ferramenta de tools.Dockerfile. Uso: tool.sh trivy
set -eu
awk -v name="$1" '$1 == "FROM" && $4 == name { print $2; found = 1 } END { exit !found }' "$(dirname "$0")/tools.Dockerfile" \
  || { echo "ferramenta desconhecida: $1" >&2; exit 1; }
