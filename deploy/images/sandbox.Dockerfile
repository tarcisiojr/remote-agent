# Sandbox de desenvolvimento (blueprint base Linux): agentd + tmux + git + Claude Code.
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/agentd ./cmd/agentd

FROM docker:29-cli AS docker

FROM debian:bookworm-slim
# Só o cliente: o dockerd, quando o blueprint pede, roda ao lado, na mesma microVM.
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker /usr/local/libexec/docker/cli-plugins /usr/local/libexec/docker/cli-plugins
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      tmux git curl ca-certificates less procps openssh-client locales \
 && sed -i 's/# pt_BR.UTF-8/pt_BR.UTF-8/; s/# en_US.UTF-8/en_US.UTF-8/' /etc/locale.gen \
 && locale-gen \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --shell /bin/bash dev \
 && mkdir -p /etc/claude-code \
 && install -o dev -g dev -m 0644 /dev/null /etc/claude-code/CLAUDE.md
# A pasta é do root: o agentd (usuário dev) só escreve o CLAUDE.md, e ninguém na
# sandbox consegue criar ou apagar um managed-settings.json posto pela empresa.

# glab: o agente abre merge requests com ele (usa GITLAB_TOKEN e GITLAB_HOST da sandbox).
ARG GLAB_VERSION=1.124.0
RUN arch="$(dpkg --print-architecture)" \
 && curl -fsSL -o /tmp/glab.deb "https://gitlab.com/gitlab-org/cli/-/releases/v${GLAB_VERSION}/downloads/glab_${GLAB_VERSION}_linux_${arch}.deb" \
 && dpkg -i /tmp/glab.deb && rm /tmp/glab.deb

COPY deploy/images/tmux.conf /etc/tmux.conf

ENV LANG=en_US.UTF-8 \
    LC_ALL=en_US.UTF-8 \
    DISABLE_AUTOUPDATER=1

USER dev
WORKDIR /home/dev
# Instalador nativo oficial do Claude Code (canal estável).
RUN curl -fsSL https://claude.ai/install.sh | bash -s stable \
 && mkdir -p /home/dev/workspace /home/dev/.remote-agents /home/dev/.agent-home/claude /home/dev/.agent-login/claude
ENV PATH=/home/dev/.local/bin:$PATH

COPY --from=build /out/agentd /usr/local/bin/agentd
ENV AGENTD_WORKDIR=/home/dev/workspace
ENTRYPOINT ["/usr/local/bin/agentd"]
