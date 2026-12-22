# Docker das sandboxes. Roda privilegiado, mas sempre dentro da microVM da
# sandbox (ver docs/architecture/04-seguranca.md); nunca use fora dela.
FROM docker:29-dind@sha256:2e5afaf0dca61bfd7da2939d4d446772b9fdcd2f9da0d18a4613d4a454dfb30c
# CAs da empresa, se houver (deploy/certs/README.md).
COPY deploy/certs/ /usr/local/share/ca-certificates/
# O upgrade traz as correções que saíram depois da imagem base.
RUN update-ca-certificates && apk upgrade --no-cache && apk add --no-cache e2fsprogs
COPY deploy/images/dockerd-sandbox.sh /usr/local/bin/dockerd-sandbox
ENTRYPOINT ["dockerd-sandbox"]
