# Sandbox de desenvolvimento (blueprint base Linux): agentd + tmux + git + Claude Code.
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/agentd ./cmd/agentd

FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      tmux git curl ca-certificates less procps openssh-client locales \
 && sed -i 's/# pt_BR.UTF-8/pt_BR.UTF-8/; s/# en_US.UTF-8/en_US.UTF-8/' /etc/locale.gen \
 && locale-gen \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --shell /bin/bash dev

COPY deploy/images/tmux.conf /etc/tmux.conf

ENV LANG=en_US.UTF-8 \
    LC_ALL=en_US.UTF-8 \
    DISABLE_AUTOUPDATER=1

USER dev
WORKDIR /home/dev
# Instalador nativo oficial do Claude Code (canal estável).
RUN curl -fsSL https://claude.ai/install.sh | bash -s stable \
 && mkdir -p /home/dev/workspace /home/dev/.remote-agents /home/dev/.agent-home/claude
ENV PATH=/home/dev/.local/bin:$PATH

COPY --from=build /out/agentd /usr/local/bin/agentd
ENV AGENTD_WORKDIR=/home/dev/workspace
ENTRYPOINT ["/usr/local/bin/agentd"]
