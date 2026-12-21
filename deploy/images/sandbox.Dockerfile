# Sandbox de desenvolvimento (blueprint base Linux): agentd + tmux + git + Claude Code e OpenCode.
FROM golang:1.27-bookworm AS build
WORKDIR /src
# CAs da empresa, se houver (deploy/certs/README.md).
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
RUN update-ca-certificates
COPY go.mod go.sum ./
# Sem valor, vale o padrão da imagem do Go.
ARG GOPROXY
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/agentd ./cmd/agentd

FROM docker:29-cli AS docker

# mise instala, sem root, as linguagens que cada repositório pedir: a imagem não
# tenta adivinhar quais.
FROM debian:bookworm-slim AS mise
ARG MISE_VERSION=v2026.12.14
# A instalação do ca-certificates já soma as CAs desta pasta às do sistema.
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates \
 && arch="$(uname -m | sed 's/x86_64/x64/; s/aarch64/arm64/')" \
 && cd /tmp && curl -fsSLO "https://github.com/jdx/mise/releases/download/${MISE_VERSION}/mise-${MISE_VERSION}-linux-${arch}" \
 && curl -fsSL "https://github.com/jdx/mise/releases/download/${MISE_VERSION}/SHASUMS256.txt" \
    | grep -E "[ /]mise-${MISE_VERSION}-linux-${arch}$" | sha256sum -c - \
 && install -m 0755 "mise-${MISE_VERSION}-linux-${arch}" /usr/local/bin/mise

FROM debian:bookworm-slim
# Só o cliente: o dockerd, quando o blueprint pede, roda ao lado, na mesma microVM.
COPY --from=mise /usr/local/bin/mise /usr/local/bin/mise
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker /usr/local/libexec/docker/cli-plugins /usr/local/libexec/docker/cli-plugins
# CAs da empresa, se houver: a instalação do ca-certificates as soma às do sistema.
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      tmux git curl ca-certificates less procps openssh-client locales \
      unzip zip xz-utils zstd bzip2 file patch jq ripgrep python3 python3-venv \
      build-essential pkg-config \
 && sed -i 's/# pt_BR.UTF-8/pt_BR.UTF-8/; s/# en_US.UTF-8/en_US.UTF-8/' /etc/locale.gen \
 && locale-gen \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --shell /bin/bash dev \
 && mkdir -p /etc/claude-code \
 && install -o dev -g dev -m 0644 /dev/null /etc/claude-code/CLAUDE.md
# A pasta é do root: o agentd (usuário dev) só escreve o CLAUDE.md, e ninguém na
# sandbox consegue criar ou apagar um managed-settings.json posto pela empresa.

COPY deploy/images/tmux.conf /etc/tmux.conf
# O shell de login refaz o PATH: devolve o das ferramentas instaladas e, no fim,
# o dos agentes cadastrados, montados em /opt/agents.
RUN printf '%s\n' '[ -z "$MISE_DATA_DIR" ] || PATH="$MISE_DATA_DIR/shims:$GOPATH/bin:$CARGO_HOME/bin:$PATH"' \
      'for d in /opt/agents/*/bin; do if [ -d "$d" ]; then PATH="$PATH:$d"; fi; done' > /etc/profile.d/remote-agents.sh

# Node e Python trazem as próprias CAs: apontam para as do sistema, que incluem
# as da empresa. O agentd soma a do Relay a NODE_EXTRA_CA_CERTS.
ENV LANG=en_US.UTF-8 \
    LC_ALL=en_US.UTF-8 \
    DISABLE_AUTOUPDATER=1 \
    NODE_EXTRA_CA_CERTS=/etc/ssl/certs/ca-certificates.crt \
    REQUESTS_CA_BUNDLE=/etc/ssl/certs/ca-certificates.crt

USER dev
WORKDIR /home/dev
# Instalador nativo oficial do Claude Code (canal estável). Baixar antes de
# rodar faz o build falhar quando o download falha; com `curl | bash`, o bash
# recebia uma entrada vazia e o passo passava sem instalar nada.
RUN curl -fsSL https://claude.ai/install.sh -o /tmp/install.sh \
 && bash /tmp/install.sh stable && rm /tmp/install.sh \
 && test -x /home/dev/.local/bin/claude \
 && mkdir -p /home/dev/workspace /home/dev/.remote-agents /home/dev/.agent-home/claude /home/dev/.agent-login/claude
# OpenCode, com versão fixa: a configuração que o agentd grava segue esta versão.
# O binário vem direto da release: o instalador oficial busca a versão em outros
# endereços, e o passo passava sem instalar nada quando um deles falhava.
ARG OPENCODE_VERSION=2.6.6
RUN arch="$(uname -m | sed 's/x86_64/x64/; s/aarch64/arm64/')" \
 && mkdir -p /home/dev/.opencode/bin \
 && curl -fsSL "https://github.com/anomalyco/opencode/releases/download/v${OPENCODE_VERSION}/opencode-linux-${arch}.tar.gz" \
    | tar -xz -C /home/dev/.opencode/bin opencode \
 && /home/dev/.opencode/bin/opencode --version | grep -qF "${OPENCODE_VERSION}"
ENV PATH=/home/dev/.local/bin:/home/dev/.opencode/bin:$PATH

COPY --from=build /out/agentd /usr/local/bin/agentd
ENV AGENTD_WORKDIR=/home/dev/workspace
ENTRYPOINT ["/usr/local/bin/agentd"]
