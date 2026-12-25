#!/bin/sh
# Confere a imagem montada, antes de publicá-la: as partes estão lá, o que foi tirado não
# voltou com uma versão nova, e o editor atende.
set -eu
at=/opt/web-editor
code="$at/server/lib/vscode"
for file in "$at/licenses/LEIAME.txt" "$at/licenses/code-server" "$at/licenses/gopls" \
  "$at/licenses/golang.go" "$at/licenses/redhat.java" "$at/licenses/detachhead.basedpyright"; do
  test -s "$file"
done
if find "$code" -name 'pty.node' -o -name 'ms-vscode.js-debug' -o -name 'copilot-sdk-*' | grep .; then
  echo "o terminal, o depurador ou o assistente voltou para a imagem" >&2
  exit 1
fi
if [ "$(cat "$at/no-extensions/extensions.json")" != "[]" ]; then
  echo "falta a lista de extensões: nenhuma linguagem funcionaria" >&2
  exit 1
fi
"$at/bin/gopls" version
"$code"/extensions/redhat.java/jre/*/bin/java -version

"$at/server/bin/code-server" --auth none --bind-addr 127.0.0.1:9 --version
# Numa cópia: o que o servidor grava aqui não pode ir para a imagem.
cp -r "$at/no-extensions" /tmp/no-extensions
"$at/server/bin/code-server" --auth none --bind-addr 127.0.0.1:8090 --user-data-dir /tmp/check \
  --extensions-dir /tmp/no-extensions --disable-telemetry --disable-update-check /tmp &
for _ in $(seq 60); do
  # A página, e não /healthz: é ela que carrega o servidor do editor.
  if "$at/server/lib/node" -e 'fetch("http://127.0.0.1:8090/?folder=/tmp").then(async r => process.exit(r.ok && (await r.text()).includes("workbench") ? 0 : 1), () => process.exit(1))'; then
    rm -rf /tmp/check /tmp/no-extensions
    exit 0
  fi
  sleep 0.5
done
echo "o editor não atendeu" >&2
exit 1
