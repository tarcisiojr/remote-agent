#!/bin/sh
# Ensaia a atualização num cluster kind descartável: instala a versão publicada,
# trabalha nela, atualiza para este código e confere o que só o Kubernetes mostra
# (test-upgrade.py). KEEP=1 mantém o cluster no final.
#
# O chart só liga o registry do cluster com sandboxes em microVM, que o kind não
# tem: a RuntimeClass "kata" daqui é o runc. O isolamento da microVM não é
# provado aqui, e sim por deploy/vm/test-isolation.py.
set -eu
# A versão publicada de onde a atualização parte. Só aqui: troque-a depois de
# publicar uma versão (docs/operations/versoes.md).
FROM=0.10.0
CHART=oci://ghcr.io/tarcisiojr/charts/remote-agents
REGISTRY=10.96.250.250:5000 # registry.clusterIP de test-upgrade-values.yaml
CLUSTER=remote-agents-upgrade
. deploy/k8s/cluster.sh

create_cluster
kubectl apply -f - <<'Y'
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata: { name: kata }
handler: runc
Y
# O nó baixa do registry do cluster sem TLS.
docker exec -i "$CLUSTER-control-plane" sh -c "mkdir -p /etc/containerd/certs.d/$REGISTRY && cat > /etc/containerd/certs.d/$REGISTRY/hosts.toml" <<Y
server = "http://$REGISTRY"
[host."http://$REGISTRY"]
  capabilities = ["pull", "resolve"]
Y

# O dockerd usa sempre o /dev/loop0: na microVM ele está livre, e aqui é o da
# máquina. Só isso muda em relação à imagem da plataforma.
kind_dockerd() {
  docker build -q -t "remote-agents/dockerd-kind:$2" - <<D
FROM $1
RUN sed -i -e 's|^LOOP=.*|LOOP=\$(losetup -f)|' -e 's|b 7 0\$|b 7 "\${LOOP#/dev/loop}"|' /usr/local/bin/dockerd-sandbox \\
 && grep -q 'losetup -f' /usr/local/bin/dockerd-sandbox
D
}
helm show values "$CHART" --version "$FROM" > "$DIR/from.yaml"
image_of() { sed -n "s/^  $1: //p" "$DIR/from.yaml"; }
kind_dockerd "$(image_of dockerd)" "$FROM"
kind_dockerd remote-agents/dockerd:dev dev
kind load docker-image --name "$CLUSTER" remote-agents/dockerd-kind:"$FROM" remote-agents/dockerd-kind:dev \
  remote-agents/web:dev remote-agents-relay:latest remote-agents-egress:latest remote-agents-controlplane:latest
prepare_platform

deploy() {
  version="$1" chart="$2"
  shift 2
  helm upgrade --install remote-agents "$chart" -n ra-control -f deploy/k8s/test-upgrade-values.yaml \
    --set images.sandbox="$REGISTRY/remote-agents/sandbox:$version" --set images.dockerd="remote-agents/dockerd-kind:$version" \
    --set images.agents.claude="$REGISTRY/remote-agents/agent-claude:$version" "$@" --wait --timeout 6m ||
    python3 deploy/k8s/kube.py "o helm não terminou de instalar a $version"
}
upgrade() {
  deploy dev deploy/helm/remote-agents --set registry.compact.enabled=true --set images.web=remote-agents/web:dev \
    --set images.controlplane=remote-agents-controlplane:latest --set images.relay=remote-agents-relay:latest \
    --set images.egress=remote-agents-egress:latest
}

deploy "$FROM" "$CHART" --version "$FROM"

# Como em docs/operations/versoes.md. As imagens dos agentes não são publicadas:
# a de partida é a deste código, com o nome da versão.
kubectl -n ra-control port-forward svc/registry 15000:5000 >/dev/null &
PUSH=$!
curl -sf --retry 40 --retry-delay 1 --retry-connrefused -o /dev/null http://localhost:15000/v2/
platform="linux/$(docker version -f '{{.Server.Arch}}')"
to_registry() {
  docker tag "$1" "localhost:15000/remote-agents/$2"
  docker push -q --platform "$platform" "localhost:15000/remote-agents/$2"
}
docker pull -q "$(image_of sandbox)"
to_registry "$(image_of sandbox)" "sandbox:$FROM"
to_registry remote-agents/sandbox:dev sandbox:dev
to_registry remote-agents/agent-claude:dev "agent-claude:$FROM"
to_registry remote-agents/agent-claude:dev agent-claude:dev
kill "$PUSH"

forward_web
export RA_TEST_COOKIES="$DIR/cookies" RA_TEST_STATE="$DIR/state.json" RA_TEST_NODE="$CLUSTER-control-plane"
python3 deploy/k8s/test-upgrade.py before
upgrade
forward_web
python3 deploy/k8s/test-upgrade.py after

# Uma atualização com o registry parado o liga de novo.
kubectl -n ra-control scale deploy/registry --replicas=0
kubectl -n ra-control wait --for=delete pod -l app=registry --timeout=60s
upgrade
[ "$(kubectl -n ra-control get deploy/registry -o jsonpath='{.status.readyReplicas}')" = 1 ] ||
  python3 deploy/k8s/kube.py "o registry parado não voltou com o helm upgrade"
echo "ok: o helm upgrade liga o registry parado"
