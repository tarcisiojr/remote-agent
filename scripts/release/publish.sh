#!/bin/sh
# Publica o que o assemble e o prove.sh prepararam. Uso: publish.sh PASTA VERSÃO REPOSITÓRIO
# SIGN=1 assina com a identidade do workflow (cosign sem chave).
#
# Tudo sobe primeiro só por digest, sem tag, e é assinado. As tags entram no fim,
# e a do chart por último: uma falha no meio não deixa versão pela metade à vista.
# Repetir é seguro; trocar o conteúdo de uma tag que já existe, não: falha.
set -eu
dir="$1" version="$2" repository="$3"
here="$(dirname "$0")"
case "$repository" in localhost:* | 127.0.0.1:*) plain=--plain-http ;; *) plain= ;; esac
images="$(python3 "$here/release.py" images)"
errors="$(mktemp)"
trap 'rm -f "$errors"' EXIT

name() { if [ "$1" = chart ]; then echo "$repository/charts/remote-agents"; else echo "$repository/remote-agents/$1"; fi; }
digest() { python3 "$here/release.py" digest "$dir/$1"; }

for item in $images chart; do
  digest="$(digest "$item")"
  # Sem referência no destino: com o digest nele, o oras releria o que acabou de
  # enviar, e o registry pode levar um instante para mostrá-lo.
  oras cp ${plain:+--to-plain-http} --no-tty --from-oci-layout "$dir/$item@$digest" "$(name "$item")"
done

# Assinar e marcar leem o que foi enviado: espera cada item aparecer.
for item in $images chart; do
  ref="$(name "$item")@$(digest "$item")"
  tries="${VISIBLE_TRIES:-24}"
  until oras resolve $plain "$ref" >/dev/null 2>"$errors"; do
    tries=$((tries - 1))
    [ "$tries" -gt 0 ] || { echo "$ref foi enviado e não apareceu no registry:" >&2; cat "$errors" >&2; exit 1; }
    sleep "${VISIBLE_WAIT:-5}"
  done
done

# Só depois do envio: num registry, um pacote que ainda não existe pode responder
# "acesso negado", e não "não encontrado".
for item in $images chart; do
  if current="$(oras resolve $plain "$(name "$item"):$version" 2>"$errors")"; then
    [ "$current" = "$(digest "$item")" ] || { echo "$(name "$item"):$version já existe com outro conteúdo ($current); lance outra versão" >&2; exit 1; }
  elif ! grep -qi 'not found' "$errors"; then
    cat "$errors" >&2
    exit 1
  fi
done

if [ -n "${SIGN:-}" ]; then
  for item in $images chart; do
    ref="$(name "$item")@$(digest "$item")"
    cosign sign --yes "$ref"
    cosign verify --certificate-oidc-issuer https://token.actions.githubusercontent.com \
      --certificate-identity "https://github.com/$GITHUB_WORKFLOW_REF" "$ref" >/dev/null
  done
fi

for item in $images chart; do
  oras tag $plain "$(name "$item")@$(digest "$item")" "$version"
done
