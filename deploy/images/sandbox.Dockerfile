# Sandbox de desenvolvimento (blueprint base Linux): agentd + tmux + git. Os
# agentes da plataforma vêm em imagens próprias (agent-*.Dockerfile).
FROM docker:29-cli@sha256:cc8dfc3346c62e18fef4a763004e6a4a09edbe23c2796b5a531bc416fea27439 AS docker

# mise instala, sem root, as linguagens que cada repositório pedir: a imagem não
# tenta adivinhar quais.
FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c AS mise
ARG MISE_VERSION=v2026.12.15
# A instalação do ca-certificates já soma as CAs desta pasta às do sistema.
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates \
 && arch="$(uname -m | sed 's/x86_64/x64/; s/aarch64/arm64/')" \
 && cd /tmp && curl -fsSLO "https://github.com/jdx/mise/releases/download/${MISE_VERSION}/mise-${MISE_VERSION}-linux-${arch}" \
 && curl -fsSL "https://github.com/jdx/mise/releases/download/${MISE_VERSION}/SHASUMS256.txt" \
    | grep -E "[ /]mise-${MISE_VERSION}-linux-${arch}$" | sha256sum -c - \
 && install -m 0755 "mise-${MISE_VERSION}-linux-${arch}" /usr/local/bin/mise

# Tudo menos o agentd: muda pouco, e os testes e2e a aproveitam entre execuções.
FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c AS base
# Só o cliente: o dockerd, quando o blueprint pede, roda ao lado, na mesma microVM.
COPY --from=mise /usr/local/bin/mise /usr/local/bin/mise
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker /usr/local/libexec/docker/cli-plugins /usr/local/libexec/docker/cli-plugins
# CAs da empresa, se houver: a instalação do ca-certificates as soma às do sistema.
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
# O upgrade traz as correções que saíram depois da imagem base. Do OpenSSH vêm o cliente e só
# o programa do SFTP, que os editores usam: quem atende o SSH é o agentd.
RUN apt-get update && apt-get upgrade -y \
 && apt-get install -y --no-install-recommends \
      tmux git curl ca-certificates less procps openssh-client openssh-sftp-server locales \
      unzip zip xz-utils zstd bzip2 file patch jq ripgrep python3 python3-venv \
      build-essential pkg-config \
 && sed -i 's/# pt_BR.UTF-8/pt_BR.UTF-8/; s/# en_US.UTF-8/en_US.UTF-8/' /etc/locale.gen \
 && locale-gen \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --shell /bin/bash dev \
 && mkdir -p /etc/claude-code/.claude /etc/remote-agents \
 && install -d -o dev -g dev /etc/claude-code/.claude/skills /etc/remote-agents/skills \
 && install -o dev -g dev -m 0644 /dev/null /etc/claude-code/CLAUDE.md
# As pastas são do root: o agentd (usuário dev) só escreve o CLAUDE.md e as
# skills dos perfis, em pastas que não dá para trocar por um link, e ninguém na
# sandbox consegue criar ou apagar um managed-settings.json posto pela empresa.

COPY deploy/images/tmux.conf /etc/tmux.conf
# O shell de login refaz o PATH: devolve o das ferramentas instaladas e, no fim,
# o dos agentes, montados em /opt/agents. Nas sessões do agente, o git da
# plataforma, que marca os commits dele, vem antes de todos.
RUN printf '%s\n' '[ -z "$MISE_DATA_DIR" ] || PATH="$MISE_DATA_DIR/shims:$GOPATH/bin:$CARGO_HOME/bin:$PATH"' \
      'for d in /opt/agents/*/bin; do if [ -d "$d" ]; then PATH="$PATH:$d"; fi; done' \
      '[ -z "$AGENTD_GIT_BIN" ] || PATH="$AGENTD_GIT_BIN:$PATH"' > /etc/profile.d/remote-agents.sh

# Node e Python trazem as próprias CAs: apontam para as do sistema, que incluem
# as da empresa. O agentd soma a do Relay a NODE_EXTRA_CA_CERTS.
ENV LANG=en_US.UTF-8 \
    LC_ALL=en_US.UTF-8 \
    DISABLE_AUTOUPDATER=1 \
    NODE_EXTRA_CA_CERTS=/etc/ssl/certs/ca-certificates.crt \
    REQUESTS_CA_BUNDLE=/etc/ssl/certs/ca-certificates.crt

USER dev
WORKDIR /home/dev
# O Claude Code e o OpenCode vêm em imagens próprias (agent-*.Dockerfile),
# montadas em /opt/agents como as dos agentes cadastrados.
RUN mkdir -p /home/dev/workspace /home/dev/.remote-agents /home/dev/.agent-home/claude /home/dev/.agent-login/claude

FROM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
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

FROM base
COPY --from=build /out/agentd /usr/local/bin/agentd
ENV AGENTD_WORKDIR=/home/dev/workspace
ENTRYPOINT ["/usr/local/bin/agentd"]
