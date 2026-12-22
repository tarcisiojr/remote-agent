#!/bin/sh
# Constrói as imagens publicáveis de uma arquitetura, com SBOM e proveniência, e
# grava cada uma como um layout OCI em PASTA/<imagem>-<arquitetura>. Nada é
# enviado. Uso: build.sh ARQUITETURA VERSÃO PASTA [IMAGEM...]
# SOURCE é o endereço do repositório de código, gravado nas imagens.
set -eu
arch="$1" version="$2" out="$3"
shift 3
here="$(dirname "$0")"
images="$(python3 "$here/release.py" images)"
# shellcheck disable=SC2086 # uma imagem por argumento
[ $# -gt 0 ] || set -- $images
builder="$(sh "$here/builder.sh")"
sbom="$(sh "$here/tool.sh" sbom)"
revision="$(git rev-parse HEAD)"
mkdir -p "$out"
for image in "$@"; do
  file="$image" cmd=""
  case "$image" in controlplane | relay | egress) file=go cmd="$image" ;; esac
  echo "== $image ($arch)"
  rm -rf "${out:?}/$image-$arch"
  docker buildx build --builder "$builder" --platform "linux/$arch" -f "deploy/images/$file.Dockerfile" --build-arg "VERSION=$version" \
    ${cmd:+--build-arg "CMD=$cmd"} \
    ${GOPROXY:+--build-arg "GOPROXY=$GOPROXY"} \
    --label "org.opencontainers.image.version=$version" --label "org.opencontainers.image.revision=$revision" \
    --label "org.opencontainers.image.source=${SOURCE:-}" --label "org.opencontainers.image.url=${SOURCE:-}" \
    --label "org.opencontainers.image.title=$image" \
    --attest type=provenance,mode=max --attest "type=sbom,generator=$sbom" \
    --progress "${PROGRESS:-plain}" --output "type=oci,tar=false,dest=$out/$image-$arch" .
done
