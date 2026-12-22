# Claude Code numa imagem própria, montada só para leitura em /opt/agents/claude
# em cada sandbox nova: a versão muda sem reconstruir os blueprints.
FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c AS install
# CAs da empresa, se houver: a instalação do ca-certificates as soma às do sistema.
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates \
 && rm -rf /var/lib/apt/lists/*
# Instalador nativo oficial (canal estável). Baixar antes de rodar faz o build
# falhar quando o download falha; com `curl | bash`, o bash recebia uma entrada
# vazia e o passo passava sem instalar nada. O instalador deixa um link em
# ~/.local/bin; a imagem leva o executável em si, que não depende da pasta.
RUN mkdir -p /opt/agents/claude/bin /tmp/home \
 && curl -fsSL https://claude.ai/install.sh -o /tmp/install.sh \
 && HOME=/tmp/home bash /tmp/install.sh stable \
 && cp -L /tmp/home/.local/bin/claude /opt/agents/claude/bin/claude \
 && /opt/agents/claude/bin/claude --version \
 && rm -rf /tmp/home /tmp/install.sh

FROM scratch
COPY --from=install /opt/agents/claude /
