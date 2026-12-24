# Interface web: arquivos estáticos e repasse de /api ao control plane.
FROM node:22-alpine@sha256:83d923b3c7447fd998cbada9d918d67f64efc7375a104f4ce681f0e8cd496400 AS build
WORKDIR /src
# CAs da empresa, se houver (deploy/certs/README.md): o Node não usa as do sistema.
COPY deploy/certs/ /certs/
RUN cat /certs/*.crt > /extra-ca.pem 2>/dev/null || true
ENV NODE_EXTRA_CA_CERTS=/extra-ca.pem
RUN npm install -g pnpm@12.30.1
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web ./
# A interface mostra estes exemplos, que importa de ../examples.
COPY examples/webhooks /examples/webhooks
RUN pnpm build

# O programa que liga o editor da pessoa à sandbox (docs/operations/editor.md), para os sistemas
# dela. Sai daqui, e não de fora: a versão é a da plataforma, e a imagem assinada o cobre.
FROM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS editor
WORKDIR /src
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
RUN update-ca-certificates
COPY go.mod go.sum ./
# Sem valor, vale o padrão da imagem do Go.
ARG GOPROXY
RUN go mod download
COPY cmd/ra-editor ./cmd/ra-editor
COPY internal/editorcli ./internal/editorcli
ARG VERSION=dev
RUN for system in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64; do \
      CGO_ENABLED=0 GOOS="${system%/*}" GOARCH="${system#*/}" go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
        -o "/downloads/ra-editor-${system%/*}-${system#*/}" ./cmd/ra-editor || exit 1; \
    done \
 && cd /downloads && sha256sum ra-editor-* > SHA256SUMS && chmod 0644 ./*

FROM nginxinc/nginx-unprivileged:1.31-alpine@sha256:b5047b9b76845eac124358373c6852377c52e4b05834a47647e955dd91cb8f1e
# As correções que saíram depois da imagem base. O apk precisa das CAs da empresa,
# se houver, só aqui: o nginx não fala com nada de fora.
USER root
COPY --from=build /extra-ca.pem /tmp/
RUN cat /etc/ssl/certs/ca-certificates.crt >> /tmp/extra-ca.pem \
 && SSL_CERT_FILE=/tmp/extra-ca.pem apk upgrade --no-cache && rm /tmp/extra-ca.pem
USER 101
COPY deploy/images/web.nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /src/dist /usr/share/nginx/html
COPY --from=editor /downloads /usr/share/nginx/html/downloads
