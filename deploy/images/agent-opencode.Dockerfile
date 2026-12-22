# OpenCode numa imagem própria, montada só para leitura em /opt/agents/opencode
# em cada sandbox nova: a versão muda sem reconstruir os blueprints.
FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c AS install
# CAs da empresa, se houver: a instalação do ca-certificates as soma às do sistema.
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates \
 && rm -rf /var/lib/apt/lists/*
# Versão fixa: a configuração que o agentd grava segue esta versão. O binário
# vem direto da release: o instalador oficial busca a versão em outros
# endereços, e o passo passava sem instalar nada quando um deles falhava.
ARG OPENCODE_VERSION=2.6.6
RUN arch="$(uname -m | sed 's/x86_64/x64/; s/aarch64/arm64/')" \
 && mkdir -p /opt/agents/opencode/bin \
 && curl -fsSL "https://github.com/anomalyco/opencode/releases/download/v${OPENCODE_VERSION}/opencode-linux-${arch}.tar.gz" \
    | tar -xz -C /opt/agents/opencode/bin opencode \
 && /opt/agents/opencode/bin/opencode --version | grep -qF "${OPENCODE_VERSION}"

FROM scratch
COPY --from=install /opt/agents/opencode /
