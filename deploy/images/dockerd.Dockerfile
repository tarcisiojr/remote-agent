# Docker das sandboxes. Roda privilegiado, mas sempre dentro da microVM da
# sandbox (ver docs/architecture/04-seguranca.md); nunca use fora dela.
FROM docker:29-dind
RUN apk add --no-cache e2fsprogs
COPY deploy/images/dockerd-sandbox.sh /usr/local/bin/dockerd-sandbox
ENTRYPOINT ["dockerd-sandbox"]
