# Navegador das sandboxes: o Chromium sem tela do Debian, montado só para leitura em
# /opt/browser nas de blueprints que o pedem (docs/operations/navegador.md). A imagem
# base não o tem, e o Debian publica as correções de segurança dele.
FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c AS install
RUN apt-get update \
 && apt-get install -y --no-install-recommends chromium-headless-shell fonts-liberation fonts-noto-color-emoji \
 && rm -rf /var/lib/apt/lists/*
COPY deploy/images/browser-pack.sh /tmp/
RUN sh /tmp/browser-pack.sh

# Sem as bibliotecas do estágio anterior: o que faltar no pacote aparece aqui, e não na
# sandbox.
FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c AS check
COPY --from=install /opt/browser /opt/browser
RUN test -s /opt/browser/licenses/LEIAME.txt && test -s /opt/browser/licenses/chromium-headless-shell && test -s /opt/browser/licenses/common-licenses/Apache-2.0
RUN LD_LIBRARY_PATH=/opt/browser/lib /opt/browser/chromium/chromium-headless-shell --version

FROM scratch
COPY --from=check /opt/browser /
