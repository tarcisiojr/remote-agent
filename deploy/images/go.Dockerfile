# Imagem genérica dos serviços Go da plataforma (relay, egress, controlplane).
# Uso: docker build --build-arg CMD=relay -f deploy/images/go.Dockerfile .
FROM golang:1.27-bookworm AS build
WORKDIR /src
# CAs da empresa, se houver (deploy/certs/README.md): valem no build e na imagem final.
COPY deploy/certs/ /usr/local/share/ca-certificates/extra/
RUN update-ca-certificates
COPY go.mod go.sum ./
# Sem valor, vale o padrão da imagem do Go.
ARG GOPROXY
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG CMD
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/app ./cmd/${CMD}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/app /app
ENTRYPOINT ["/app"]
