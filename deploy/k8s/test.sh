#!/bin/sh
# Testa o provider Kubernetes num cluster kind descartável.
# Usa kubeconfig próprio: o seu contexto do kubectl não é alterado.
# KEEP=1 mantém o cluster no final.
set -eu
CLUSTER=remote-agents-test
DIR="$(mktemp -d)"
export KUBECONFIG="${TEST_KUBECONFIG:-$DIR/kubeconfig}"

cleanup() {
  [ -n "${KEEP:-}" ] || kind delete cluster --name "$CLUSTER"
  rm -rf "$DIR"
}
trap cleanup EXIT

if kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  kind export kubeconfig --name "$CLUSTER"
else
  kind create cluster --name "$CLUSTER" --wait 180s
fi
kind load docker-image --name "$CLUSTER" remote-agents/sandbox:dev remote-agents-relay:latest remote-agents-egress:latest
kubectl apply -f deploy/k8s/sandboxes.yaml
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=relay -addext "subjectAltName=DNS:relay.ra-control" \
  -keyout "$DIR/relay.key" -out "$DIR/relay.crt" 2>/dev/null
kubectl -n ra-control create secret tls relay-tls --cert "$DIR/relay.crt" --key "$DIR/relay.key" --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f deploy/k8s/test-services.yaml
kubectl -n ra-control rollout status deploy/relay deploy/egress --timeout 120s

# O teste usa a service account do control plane, com o RBAC de produção.
kubectl -n ra-control create token controlplane > "$DIR/token"
kubectl config view --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d > "$DIR/ca.crt"
RA_TEST_KUBE_URL="$(kubectl config view -o jsonpath='{.clusters[0].cluster.server}')" \
RA_TEST_KUBE_TOKEN="$DIR/token" RA_TEST_KUBE_CA="$DIR/ca.crt" RA_TEST_RELAY_CA="$DIR/relay.crt" \
  go test -count=1 -v -timeout 15m -run TestKubernetesReal ./internal/controlplane/provider
