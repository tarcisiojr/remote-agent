# Ferramenta de backup: pg_dump e pg_restore, age e Python. Construa-a na mesma
# versão da plataforma instalada: é por ela que a restauração sabe quais
# migrações o código conhece (docs/operations/backup.md).
# Uso: docker build -f scripts/backup/Dockerfile .
ARG BASE=postgres:17-alpine@sha256:84962f84a57fd2e6333de040999ad81cb6497e10bbf428579955fec06c5db325
FROM ${BASE}
# CAs da empresa, se houver (deploy/certs/README.md): valem no build e ao falar
# com o cofre.
COPY deploy/certs/ /tmp/certs/
RUN find /tmp/certs -name '*.crt' -exec cat {} + >> /etc/ssl/certs/ca-certificates.crt; rm -r /tmp/certs \
 && apk upgrade --no-cache && apk add --no-cache age python3
COPY scripts/backup/*.py /backup/
COPY internal/controlplane/pgstore/migrations/ /backup/migrations/
COPY deploy/helm/remote-agents/Chart.yaml /backup/
ENV PYTHONDONTWRITEBYTECODE=1
USER postgres
ENTRYPOINT ["python3", "/backup/backup.py"]
CMD ["--help"]
