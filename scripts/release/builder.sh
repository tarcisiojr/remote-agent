#!/bin/sh
# Garante um builder do buildx com o BuildKit fixado por digest e mostra o nome
# dele: o embutido no Docker nem sempre grava layouts OCI com atestados.
# BUILDX_BUILDER escolhe outro.
set -eu
image="$(sh "$(dirname "$0")/tool.sh" buildkit)"
name="${BUILDX_BUILDER:-remote-agents-release}"
docker buildx inspect "$name" >/dev/null 2>&1 || docker buildx create --name "$name" --driver docker-container \
  --driver-opt "image=$image" >/dev/null
echo "$name"
