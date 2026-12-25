#!/bin/sh
# Junta em /opt/web-editor o code-server e as extensões de linguagem, em versões fixas e com
# a soma conferida, e tira o que o editor da plataforma não oferece.
set -eu
out=/opt/web-editor
mkdir -p "$out/licenses" "$out/no-extensions" /tmp/get
# Sem esta lista, e sem poder criá-la na imagem só de leitura, o editor abre e não liga
# nenhuma extensão, nem as embutidas.
echo '[]' > "$out/no-extensions/extensions.json"
cd /tmp/get

case "$(uname -m)" in
  x86_64)
    arch=amd64 java_arch=linux-x64
    server_sum=91df6a8166151ff511b353a9e6b55eb07ac510c72f22d1ec2b6283e97a3bdd1a
    java_sum=3fb1ebbeac6fc13f34aa3db56df8b2939ef4e272c6663f934f322760caff6b59 ;;
  aarch64)
    arch=arm64 java_arch=linux-arm64
    server_sum=c63a93feaf4f902ca3af7a0ce784777d0a0abbcfcf29376a722406696b75b4ef
    java_sum=acfb2f86ffe7904ed47a780969b8ce2734eebad41c8c29c5bded407b53149c41 ;;
  *) echo "arquitetura sem editor: $(uname -m)" >&2; exit 1 ;;
esac

get() { # get ENDEREÇO SOMA ARQUIVO
  curl -fsSL --retry 3 -o "$3" "$1"
  echo "$2  $3" | sha256sum -c -
}

server=4.151.0
get "https://github.com/coder/code-server/releases/download/v$server/code-server-$server-linux-$arch.tar.gz" "$server_sum" server.tgz
mkdir "$out/server"
tar xzf server.tgz -C "$out/server" --strip-components 1
cp "$out/server/LICENSE" "$out/licenses/code-server"
cp "$out/server/ThirdPartyNotices.txt" "$out/licenses/vscode-terceiros"

# Sem estas partes não há terminal, tarefa, depurador, assistente nem login de terceiros,
# e a imagem fica com pouco mais da metade do tamanho.
code="$out/server/lib/vscode"
rm -r "$code/node_modules/node-pty" "$code/node_modules/@microsoft/copilot-sdk"* "$code/node_modules/@devcontainers"
# Só a compilação do sqlite, que já vem pronto, usava este; ele acumula falhas graves.
rm -r "$code/node_modules/tar"
# O servidor importa estes nomes ao abrir a página, mesmo com o assistente desligado.
sdk="$code/node_modules/@microsoft/copilot-sdk"
mkdir "$sdk"
echo '{ "name": "@microsoft/copilot-sdk", "version": "0.0.0", "type": "module", "main": "index.js" }' > "$sdk/package.json"
echo 'export class CopilotClient {}; export class RuntimeConnection {}' > "$sdk/index.js"
for name in copilot ms-vscode.js-debug ms-vscode.js-debug-companion ms-vscode.vscode-js-profile-table \
  debug-auto-launch debug-server-ready terminal-suggest npm gulp grunt jake tunnel-forwarding \
  github github-authentication microsoft-authentication simple-browser; do
  rm -r "$code/extensions/$name"
done

# As extensões entram como as embutidas: ninguém as tira, atualiza ou troca pela tela. Todas
# vêm do Open VSX, com licença que permite redistribuir.
extension() { # extension NOME ENDEREÇO SOMA
  get "https://open-vsx.org/api/$2" "$3" "$1.vsix"
  unzip -q "$1.vsix" 'extension/*' -d "$1"
  mv "$1/extension" "$code/extensions/$1"
  cp "$code/extensions/$1/LICENSE.txt" "$out/licenses/$1"
}
go=0.60.0 java=1.60.2026122308 python=1.40.3
extension golang.go "golang/Go/$go/file/golang.Go-$go.vsix" 82de4771d5db6172739d6267a3a7c49045f1928fb181d75c4b0ef97bca15f677
extension redhat.java "redhat/java/$java_arch/$java/file/redhat.java-$java@$java_arch.vsix" "$java_sum"
extension detachhead.basedpyright "detachhead/basedpyright/$python/file/detachhead.basedpyright-$python.vsix" 416d421b3b98935181b071744fcc6dafc5d4b3ad1af0a1a41ec1e48df00ff269
# O unzip não guarda a permissão de execução do Java que vem na extensão.
chmod +x "$code"/extensions/redhat.java/jre/*/bin/* "$code"/extensions/redhat.java/jre/*/lib/jspawnhelper

# O estilo que esconde os menus do que foi tirado.
page="$code/out/vs/code/browser/workbench/workbench.html"
grep -q '</head>' "$page"
sed -i '/<\/head>/{
r /tmp/web-editor/hide.html
N
}' "$page"
grep -q 'remote-agents' "$page"

cp /tmp/web-editor/settings.json /tmp/web-editor/keybindings.json "$out/"
cp /tmp/web-editor/check.sh "$out/"
cat > "$out/licenses/LEIAME.txt" <<TXT
O que vai nesta imagem, com o aviso de cada parte nesta pasta:
code-server $server (MIT) https://github.com/coder/code-server
golang.go $go (MIT) https://github.com/golang/vscode-go
redhat.java $java (EPL-2.0) https://github.com/redhat-developer/vscode-java
  O Java que vem nela é GPL-2.0 com a Classpath Exception; os avisos estão em
  server/lib/vscode/extensions/redhat.java/jre/*/legal.
detachhead.basedpyright $python (MIT) https://github.com/DetachHead/basedpyright
gopls (BSD-3-Clause) https://go.googlesource.com/tools
TXT
