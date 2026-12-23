#!/bin/sh
# Roda o TestRealBrowser com o navegador da imagem, como numa sandbox: sem root, sem
# capabilities, sem rede e com a memória limitada. Uso: browser-test.sh IMAGEM
set -eu
image="$1"
name="ra-browser-test-$$"
dir="$(mktemp -d)"
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf "$dir"' EXIT
arch="$(docker version -f '{{.Server.Arch}}')"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -o "$dir/browser.test" ./internal/agentd/browser
# A cópia em vez de um volume: o Docker pode estar numa máquina virtual.
docker create --name "$name" --user 1000:1000 --cap-drop ALL --security-opt no-new-privileges --network none --memory 2g \
  --mount "type=image,source=$image,target=/opt/browser" -e BROWSER_DIR=/opt/browser -e HOME=/tmp \
  debian:bookworm-slim /tmp/browser.test -test.run '^TestRealBrowser$' -test.v >/dev/null
docker cp -q "$dir/browser.test" "$name:/tmp/browser.test"
docker start -a "$name"
