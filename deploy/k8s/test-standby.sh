#!/bin/sh
# Ensaia a reserva do control plane num cluster kind descartável, de dois nós: atualiza da
# versão publicada ligando a opção, derruba a réplica ativa de vários jeitos, mede quanto a
# plataforma fica parada em cada um e desliga a opção. KEEP=1 mantém o cluster no final.
set -eu
FROM=0.7.0 # uma versão que não conhece a reserva: não muda
CHART=oci://ghcr.io/tarcisiojr/charts/remote-agents
CLUSTER="${CLUSTER:-remote-agents-standby}"
. deploy/k8s/cluster.sh
cat > "$DIR/kind.yaml" <<'Y'
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes: [{ role: control-plane }, { role: worker }]
Y
KIND_CONFIG="$DIR/kind.yaml"
create_cluster
kubectl taint nodes --all node-role.kubernetes.io/control-plane- 2>/dev/null || true

prefix="${IMAGE_PREFIX:-remote-agents-}" tag="${IMAGE_TAG:-latest}" # os que o compose constrói
load_images "${SANDBOX_IMAGE:=remote-agents/sandbox:dev}" remote-agents/agent-claude:dev \
  "${prefix}relay:$tag" "${prefix}egress:$tag" "${prefix}controlplane:$tag" "${WEB_IMAGE:=remote-agents/web:dev}" \
  openbao/openbao:2.7.4
prepare_platform
kubectl apply -f deploy/k8s/test-openbao.yaml
kubectl -n ra-control patch secret remote-agents --type merge -p '{"stringData":{"OPENBAO_TOKEN":"teste","ADMIN_PASSWORD":"senha-de-teste-1"}}'
kubectl -n ra-test rollout status deploy/openbao --timeout 120s

deploy() {
  chart="$1"
  shift
  # shellcheck disable=SC2086 # WAIT vazio não passa nada
  helm upgrade --install remote-agents "$chart" -n ra-control -f deploy/k8s/test-standby-values.yaml \
    --set images.sandbox="$SANDBOX_IMAGE" --set images.agents.claude=remote-agents/agent-claude:dev \
    "$@" ${WAIT---wait} --timeout 5m || python3 deploy/k8s/kube.py "o helm não terminou"
}
# --reset-values: os valores são sempre os do arquivo mais os daqui.
current() {
  deploy deploy/helm/remote-agents --reset-values --set images.controlplane="${prefix}controlplane:$tag" \
    --set images.relay="${prefix}relay:$tag" --set images.egress="${prefix}egress:$tag" --set images.web="$WEB_IMAGE" "$@"
}
export RA_TEST_COOKIES="${RA_TEST_COOKIES:-$DIR/cookies}" RA_TEST_STATE="${RA_TEST_STATE:-$DIR/state.json}"
deploy "$CHART" --version "$FROM"
forward_web
python3 deploy/k8s/test-standby.py before
# Ligar a opção com uma réplica nova que não sobe não pode tirar a plataforma do ar: o pod
# antigo, com o rótulo posto antes, continua recebendo o tráfego.
kubectl -n ra-control label pod -l app=controlplane remote-agents.active=true
(WAIT=""; current --set highAvailability.enabled=true --set images.controlplane=nao-existe.invalid/x:1)
forward_web
python3 deploy/k8s/test-standby.py stuck
current --set highAvailability.enabled=true
forward_web
python3 deploy/k8s/test-standby.py during
current
forward_web
python3 deploy/k8s/test-standby.py after
