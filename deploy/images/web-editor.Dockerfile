# Editor no navegador (docs/operations/editor-no-navegador.md): o code-server, as extensões
# de linguagem e o agentd que o liga à plataforma. É montado só para leitura em
# /opt/web-editor, num ambiente à parte do da sandbox. Terminal, depurador, tarefas e loja
# não vão na imagem.
FROM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS gopls
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
RUN update-ca-certificates
ARG GOPROXY
# A soma do módulo é conferida no sum.golang.org.
ARG GOPLS_VERSION=v0.25.0
RUN CGO_ENABLED=0 go install -trimpath -ldflags "-s -w" "golang.org/x/tools/gopls@${GOPLS_VERSION}" \
 && install -D -m 0644 "$(go env GOMODCACHE)/golang.org/x/tools/gopls@${GOPLS_VERSION}/LICENSE" /out/licenses/gopls \
 && install -D /go/bin/gopls /out/bin/gopls

FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c AS install
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates jq unzip \
 && rm -rf /var/lib/apt/lists/*
COPY deploy/images/web-editor/ /tmp/web-editor/
RUN sh /tmp/web-editor/pack.sh

FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c AS check
RUN apt-get update && apt-get install -y --no-install-recommends libstdc++6 && rm -rf /var/lib/apt/lists/*
COPY --from=install /opt/web-editor /opt/web-editor
COPY --from=gopls /out /opt/web-editor
RUN sh /opt/web-editor/check.sh && rm /opt/web-editor/check.sh

# Tudo menos o agentd: muda pouco, e os testes e2e a aproveitam entre execuções.
FROM scratch AS base
COPY --from=check /opt/web-editor /

FROM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
WORKDIR /src
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
RUN update-ca-certificates
COPY go.mod go.sum ./
ARG GOPROXY
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/agentd ./cmd/agentd

FROM base
# O agentd vem com o editor, e não da imagem da sandbox: a de um blueprint antigo não teria
# este modo.
COPY --from=build /out/agentd /bin/agentd
