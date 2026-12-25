#!/bin/sh
# Instala o chart num cluster kind descartável e testa a plataforma e o provider.
# KEEP=1 mantém o cluster no final.
set -eu
CLUSTER=remote-agents-test
. deploy/k8s/cluster.sh

create_cluster
kind load docker-image --name "$CLUSTER" remote-agents/sandbox:dev remote-agents/web:dev remote-agents/web-editor:dev \
  remote-agents/agent-claude:dev remote-agents/agent-opencode:dev \
  remote-agents-relay:latest remote-agents-egress:latest remote-agents-controlplane:latest
prepare_platform
helm upgrade --install remote-agents deploy/helm/remote-agents -n ra-control -f deploy/k8s/test-values.yaml --wait --timeout 3m || {
  kubectl -n ra-control get pods; kubectl -n ra-control logs deploy/controlplane --tail 20; exit 1
}

forward_web
python3 deploy/k8s/test-e2e.py

# O teste usa a service account do control plane, com o RBAC de produção.
kubectl -n ra-control create token controlplane > "$DIR/token"
kubectl config view --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d > "$DIR/ca.crt"
RA_TEST_KUBE_URL="$(kubectl config view -o jsonpath='{.clusters[0].cluster.server}')" \
RA_TEST_KUBE_TOKEN="$DIR/token" RA_TEST_KUBE_CA="$DIR/ca.crt" RA_TEST_RELAY_CA="$DIR/relay.crt" \
  go test -count=1 -v -timeout 15m -run TestKubernetesReal ./internal/controlplane/provider
