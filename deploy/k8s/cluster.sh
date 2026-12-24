# shellcheck shell=sh
# O que os testes num cluster kind têm em comum. Quem usa define CLUSTER antes de
# ler este arquivo, na raiz do código. Usa kubeconfig próprio: o seu contexto do
# kubectl não é alterado. KEEP=1 mantém o cluster no final.
DIR="$(mktemp -d)"
export KUBECONFIG="${TEST_KUBECONFIG:-$DIR/kubeconfig}"

FORWARD=
stop_forward() {
  [ -z "$FORWARD" ] || kill "$FORWARD" 2>/dev/null || true
}
cleanup() {
  stop_forward
  [ -n "${KEEP:-}" ] || kind delete cluster --name "$CLUSTER"
  rm -rf "$DIR"
}
trap cleanup EXIT

create_cluster() {
  if kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
    kind export kubeconfig --name "$CLUSTER"
  else
    kind create cluster --name "$CLUSTER" ${KIND_CONFIG:+--config "$KIND_CONFIG"} --wait 180s
  fi
}

# Leva imagens ao cluster, baixando a que falta. Uma pública tem várias arquiteturas, e o
# kind só carrega a local.
load_images() {
  for image in "$@"; do
    docker image inspect "$image" >/dev/null 2>&1 || docker pull -q "$image"
  done
  docker save --platform "linux/$(docker version -f '{{.Server.Arch}}')" "$@" -o "$DIR/images.tar"
  kind load image-archive --name "$CLUSTER" "$DIR/images.tar"
  rm "$DIR/images.tar"
}

# Banco descartável e os Secrets que o chart espera.
prepare_platform() {
  load_images postgres:17-alpine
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
}

# A interface em localhost:18080 (80 no Service, 8080 no pod). O encaminhamento é de um pod, o
# de WEB_TARGET se definido: chame de novo depois de trocá-lo.
forward_web() {
  stop_forward
  kubectl -n ra-control port-forward "${WEB_TARGET:-svc/web}" "18080:${WEB_TARGET:+80}80" >/dev/null &
  FORWARD=$!
  curl -sf --retry 40 --retry-delay 1 --retry-all-errors -o /dev/null http://localhost:18080/healthz
}
