# Docker das sandboxes. Roda privilegiado, mas sempre dentro da microVM da
# sandbox (ver docs/architecture/04-seguranca.md); nunca use fora dela.
FROM docker:29-dind@sha256:2e5afaf0dca61bfd7da2939d4d446772b9fdcd2f9da0d18a4613d4a454dfb30c
# CAs da empresa, se houver (deploy/certs/README.md).
COPY deploy/certs/ /tmp/certs/
# Só os .crt: o Alpine juntaria ao pacote de CAs qualquer arquivo da pasta. O
# upgrade traz as correções que saíram depois da imagem base.
RUN find /tmp/certs -name '*.crt' -exec cp {} /usr/local/share/ca-certificates/ \; && rm -r /tmp/certs \
 && update-ca-certificates && apk upgrade --no-cache && apk add --no-cache e2fsprogs
COPY deploy/images/dockerd-sandbox.sh /usr/local/bin/dockerd-sandbox
ENTRYPOINT ["dockerd-sandbox"]
