#!/bin/sh
# Ensaia a reserva num cluster kind descartável, de dois nós. Uso: test-standby.sh PARTE
#   controlplane  atualiza da versão publicada ligando a opção e derruba a réplica ativa do
#                 control plane de vários jeitos
#   relay         atualiza da primeira versão com a opção, em que o Relay ainda não tinha
#                 reserva, derruba o ativo de vários jeitos e, por fim, o nó com as duas ativas
# As duas medem quanto a plataforma fica parada em cada caso e desligam a opção no fim.
# KEEP=1 mantém o cluster no final.
set -eu
PART="$1"
case "$PART" in # versões que não conhecem a reserva de cada um: não mudam
  controlplane) FROM=0.7.0 ;;
  relay) FROM=0.9.0 ;;
  *) echo "uso: test-standby.sh controlplane|relay" >&2; exit 2 ;;
esac
CHART=oci://ghcr.io/tarcisiojr/charts/remote-agents
CLUSTER="${CLUSTER:-remote-agents-standby-$PART}"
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
load_images "${SANDBOX_IMAGE:=remote-agents/sandbox:dev}" "${AGENT_IMAGE:=remote-agents/agent-claude:dev}" \
  "${prefix}relay:$tag" "${prefix}egress:$tag" "${prefix}controlplane:$tag" "${WEB_IMAGE:=remote-agents/web:dev}" \
  openbao/openbao:2.7.4
# Na parte do Relay, um nó cai: o banco, o cofre e a sandbox ficam no outro.
worker="$CLUSTER-worker"
[ "$PART" != relay ] || kubectl cordon "$worker"
prepare_platform
kubectl apply -f deploy/k8s/test-openbao.yaml
kubectl -n ra-control patch secret remote-agents --type merge -p '{"stringData":{"OPENBAO_TOKEN":"teste","ADMIN_PASSWORD":"senha-de-teste-1"}}'
kubectl -n ra-test rollout status deploy/openbao --timeout 120s

deploy() {
  chart="$1"
  shift
  # shellcheck disable=SC2086 # WAIT vazio não passa nada
  helm upgrade --install remote-agents "$chart" -n ra-control -f deploy/k8s/test-standby-values.yaml \
    --set images.sandbox="$SANDBOX_IMAGE" --set images.agents.claude="$AGENT_IMAGE" \
    "$@" ${WAIT---wait} --timeout 5m || python3 deploy/k8s/kube.py "o helm não terminou"
}
# --reset-values: os valores são sempre os do arquivo mais os daqui.
current() {
  deploy deploy/helm/remote-agents --reset-values --set images.controlplane="${prefix}controlplane:$tag" \
    --set images.relay="${prefix}relay:$tag" --set images.egress="${prefix}egress:$tag" --set images.web="$WEB_IMAGE" "$@"
}
# Encaminha para a interface que não está no nó que vai cair. A mais nova: a outra pode estar
# terminando.
web_beside() {
  WEB_TARGET="$(kubectl -n ra-control get pods -l app=web --field-selector "spec.nodeName!=$1,status.phase=Running" --sort-by .metadata.creationTimestamp -o name | tail -1)"
  forward_web
  WEB_TARGET=
}
new_web() {
  kubectl -n ra-control rollout status deploy/web --timeout 180s
  web_beside nenhum
}
export RA_TEST_COOKIES="${RA_TEST_COOKIES:-$DIR/cookies}" RA_TEST_STATE="${RA_TEST_STATE:-$DIR/state.json}"
if [ "$PART" = relay ]; then
  export RA_TEST_LOST_NODE="$worker"
  test=deploy/k8s/test-standby-relay.py
  kubectl uncordon "$worker"
  deploy "$CHART" --version "$FROM" --set highAvailability.enabled=true
  web_beside "$worker"
  kubectl cordon "$worker"
  python3 $test before
  kubectl uncordon "$worker"
  kubectl -n ra-control label pod -l app=relay remote-agents.active=true
  # A interface fica a da versão publicada, para a medição não cair com o pod dela.
  WEB_IMAGE="$(kubectl -n ra-control get deploy web -o jsonpath='{.spec.template.spec.containers[0].image}')"
  (WAIT=""; current --set highAvailability.enabled=true)
  python3 $test upgrade
  python3 $test during
  current
  new_web
  python3 $test after
  exit
fi
deploy "$CHART" --version "$FROM"
forward_web
python3 deploy/k8s/test-standby.py before
# Ligar a opção com uma réplica nova que não sobe não pode tirar a plataforma do ar: o pod
# antigo, com o rótulo posto antes, continua recebendo o tráfego.
kubectl -n ra-control label pod -l "app in (controlplane, relay)" remote-agents.active=true
(WAIT=""; current --set highAvailability.enabled=true --set images.controlplane=nao-existe.invalid/x:1 --set images.relay=nao-existe.invalid/x:1)
new_web
python3 deploy/k8s/test-standby.py stuck
current --set highAvailability.enabled=true
new_web
python3 deploy/k8s/test-standby.py during
current
new_web
python3 deploy/k8s/test-standby.py after
