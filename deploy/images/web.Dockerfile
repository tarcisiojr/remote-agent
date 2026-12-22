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

FROM nginxinc/nginx-unprivileged:1.29-alpine@sha256:0c79d56aee561a1d81c63f00eee5fb5fe29279560cdc55e91425133104c7fbe6
# As correções que saíram depois da imagem base. O apk precisa das CAs da empresa,
# se houver, só aqui: o nginx não fala com nada de fora.
USER root
COPY --from=build /extra-ca.pem /tmp/
RUN cat /etc/ssl/certs/ca-certificates.crt >> /tmp/extra-ca.pem \
 && SSL_CERT_FILE=/tmp/extra-ca.pem apk upgrade --no-cache && rm /tmp/extra-ca.pem
USER 101
COPY deploy/images/web.nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /src/dist /usr/share/nginx/html
