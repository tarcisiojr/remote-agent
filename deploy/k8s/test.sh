#!/bin/sh
# Instala o chart num cluster kind descartável e testa a plataforma e o provider.
# Usa kubeconfig próprio: o seu contexto do kubectl não é alterado.
# KEEP=1 mantém o cluster no final.
set -eu
CLUSTER=remote-agents-test
DIR="$(mktemp -d)"
export KUBECONFIG="${TEST_KUBECONFIG:-$DIR/kubeconfig}"

FORWARD=
cleanup() {
  [ -z "$FORWARD" ] || kill "$FORWARD" 2>/dev/null || true
  [ -n "${KEEP:-}" ] || kind delete cluster --name "$CLUSTER"
  rm -rf "$DIR"
}
trap cleanup EXIT

if kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  kind export kubeconfig --name "$CLUSTER"
else
  kind create cluster --name "$CLUSTER" --wait 180s
fi
docker image inspect postgres:17-alpine >/dev/null 2>&1 || docker pull -q postgres:17-alpine
kind load docker-image --name "$CLUSTER" remote-agents/sandbox:dev remote-agents/web:dev \
  remote-agents/agent-claude:dev remote-agents/agent-opencode:dev \
  remote-agents-relay:latest remote-agents-egress:latest remote-agents-controlplane:latest
# A imagem do Postgres tem várias arquiteturas; o kind só carrega a local.
docker save --platform "linux/$(docker version -f '{{.Server.Arch}}')" postgres:17-alpine -o "$DIR/postgres.tar"
kind load image-archive --name "$CLUSTER" "$DIR/postgres.tar"
kubectl create namespace ra-control --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f deploy/k8s/test-postgres.yaml
kubectl -n ra-test rollout status deploy/postgres --timeout 120s

openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=relay -addext "subjectAltName=DNS:relay.ra-control.svc" \
  -keyout "$DIR/relay.key" -out "$DIR/relay.crt" 2>/dev/null
kubectl -n ra-control create secret generic relay-tls --from-file tls.crt="$DIR/relay.crt" \
  --from-file tls.key="$DIR/relay.key" --from-file ca.crt="$DIR/relay.crt" --dry-run=client -o yaml | kubectl apply -f -
kubectl -n ra-control create secret generic remote-agents \
  --from-literal AGENT_KEY=chave-de-teste-chave-de-teste-chave-de-teste \
  --from-literal RELAY_API_TOKEN=token-de-teste-token-de-teste-token-de-teste \
  --from-literal CP_DATABASE_URL='postgres://postgres:teste@postgres.ra-test:5432/postgres?sslmode=disable' \
  --dry-run=client -o yaml | kubectl apply -f -
helm upgrade --install remote-agents deploy/helm/remote-agents -n ra-control -f deploy/k8s/test-values.yaml --wait --timeout 3m || {
  kubectl -n ra-control get pods; kubectl -n ra-control logs deploy/controlplane --tail 20; exit 1
}

kubectl -n ra-control port-forward svc/web 18080:80 >/dev/null &
FORWARD=$!
curl -sf --retry 40 --retry-delay 1 --retry-connrefused -o /dev/null http://localhost:18080/healthz
python3 deploy/k8s/test-e2e.py

# O teste usa a service account do control plane, com o RBAC de produção.
kubectl -n ra-control create token controlplane > "$DIR/token"
kubectl config view --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d > "$DIR/ca.crt"
RA_TEST_KUBE_URL="$(kubectl config view -o jsonpath='{.clusters[0].cluster.server}')" \
RA_TEST_KUBE_TOKEN="$DIR/token" RA_TEST_KUBE_CA="$DIR/ca.crt" RA_TEST_RELAY_CA="$DIR/relay.crt" \
  go test -count=1 -v -timeout 15m -run TestKubernetesReal ./internal/controlplane/provider
