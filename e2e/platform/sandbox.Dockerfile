# A imagem da sandbox com o agentd recém-compilado: a base é a etapa "base" de
# deploy/images/sandbox.Dockerfile.
ARG BASE
FROM ${BASE}
COPY agentd /usr/local/bin/agentd
ENV AGENTD_WORKDIR=/home/dev/workspace
ENTRYPOINT ["/usr/local/bin/agentd"]
