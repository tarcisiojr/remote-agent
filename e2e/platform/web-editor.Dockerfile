# O editor no navegador com o agentd recém-compilado: a base é a etapa "base" de
# deploy/images/web-editor.Dockerfile.
ARG BASE
FROM ${BASE}
COPY agentd /bin/agentd
