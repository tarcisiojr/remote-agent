#!/bin/sh
# Procura vulnerabilidades altas ou críticas que já têm correção, e falha se achar.
# As exceções, com motivo e validade, ficam em .trivyignore.yaml.
# Uso: scan.sh repo                 dependências do Go e da web
#      scan.sh layout PASTA...      caminho absoluto de imagens feitas por build.sh
#      scan.sh image REFERÊNCIA...  imagens de um registry
set -eu
mode="$1"
shift
root="$(cd "$(dirname "$0")/../.." && pwd)"
image="$(sh "$root/scripts/release/tool.sh" trivy)"
cache="${TRIVY_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/remote-agents-trivy}"
mkdir -p "$cache"

# O scanner não recebe segredo nem o socket do Docker, e só lê o que examina.
# SSL_CERT_DIR soma as CAs de deploy/certs, para redes que inspecionam o TLS.
trivy() { # trivy "MONTAGENS" COMANDO ARGUMENTOS...
  mounts="$1" kind="$2"
  shift 2
  # shellcheck disable=SC2086 # cada montagem é um par de argumentos
  docker run --rm --user "$(id -u):$(id -g)" --cap-drop ALL --security-opt no-new-privileges $mounts \
    -v "$cache:/cache" -v "$root/.trivyignore.yaml:/ignore.yaml:ro" -v "$root/deploy/certs:/certs:ro" \
    -e SSL_CERT_DIR=/etc/ssl/certs:/certs -w /tmp "$image" --cache-dir /cache "$kind" --quiet --scanners vuln \
    --severity HIGH,CRITICAL --ignore-unfixed --ignorefile /ignore.yaml --exit-code 1 "$@"
}

found=0
cd "$root"
[ "$mode" = repo ] || [ $# -gt 0 ] || { echo "nada a examinar: informe ao menos um alvo" >&2; exit 2; }
case "$mode" in
  repo)
    # Só os arquivos de dependências: a pasta pode ter segredos locais.
    files="$(git ls-files go.mod go.sum '*package.json' '*pnpm-lock.yaml')"
    locks="$(git ls-files go.mod '*pnpm-lock.yaml')"
    [ -n "$locks" ] || { echo "nenhum arquivo de dependências encontrado" >&2; exit 1; }
    mounts=
    for file in $files; do
      mounts="$mounts -v $root/$file:/target/$file:ro"
    done
    report="$(trivy "$mounts" fs --include-dev-deps /target)" || found=1
    echo "$report"
    # Sem os arquivos, o scanner não acharia nada e passaria.
    for file in $locks; do
      echo "$report" | grep -q " $file " || { echo "$file não foi examinado" >&2; exit 1; }
    done
    ;;
  layout) for dir in "$@"; do echo "== $dir"; trivy "-v $dir:/target:ro" image --input /target || found=1; done ;;
  image) for ref in "$@"; do echo "== $ref"; trivy "" image "$ref" || found=1; done ;;
  *) echo "modo desconhecido: $mode" >&2; exit 2 ;;
esac
[ "$found" = 0 ] || { echo "a varredura falhou ou achou vulnerabilidade com correção: atualize, ou registre a exceção em .trivyignore.yaml" >&2; exit 1; }
