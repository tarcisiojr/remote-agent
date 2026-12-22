#!/bin/sh
# Constrói e instala a plataforma na VM de teste. Roda como root, na raiz do
# código, depois do setup.sh; pode repetir para atualizar.
# BLOCKED_CIDRS: redes internas fora das faixas usuais (veja blocked-cidrs.sh).
set -eu
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
TAG="${TAG:-vm-$(date +%Y%m%d%H%M%S)}"
DIR="$(mktemp -d)"
trap 'rm -rf "$DIR"' EXIT
apply() { kubectl apply -f - >/dev/null; }
# Antes do build, para uma rede inválida não custar minutos.
BLOCKED="$(sh deploy/vm/blocked-cidrs.sh)"

# As atualizações automáticas de segurança continuam, mas sem reiniciar o k3s a
# cada pacote: numa atualização grande, o needrestart o reiniciou dezenas de
# vezes e derrubou o deploy que rodava ao mesmo tempo. O k3s pega as
# bibliotecas novas no próximo boot.
mkdir -p /etc/needrestart/conf.d
cat > /etc/needrestart/conf.d/remote-agents.conf <<'U'
$nrconf{override_rc}{qr(^k3s)} = 0;
U

# --- imagens, construídas fora do host (SKIP_BUILD=1 usa as de $TAG)
if [ -z "${SKIP_BUILD:-}" ]; then
kubectl create namespace ra-build --dry-run=client -o yaml | apply
kubectl -n ra-build create configmap dockerd-sandbox --from-file deploy/images/dockerd-sandbox.sh --dry-run=client -o yaml | apply
kubectl -n ra-build delete pod builder --ignore-not-found >/dev/null # sobra de uma execução que falhou
kubectl apply -f deploy/vm/builder.yaml >/dev/null
# Logo depois de ligar a VM, o cluster ainda pode estar subindo.
for _ in $(seq 60); do kubectl get --raw /readyz >/dev/null 2>&1 && break; sleep 3; done
kubectl -n kube-system rollout status deploy/coredns --timeout=180s >/dev/null
kubectl -n ra-build wait --for=condition=Ready pod/builder --timeout=240s
builder() { kubectl -n ra-build exec -i builder -- "$@"; }
tar c cmd internal go.mod go.sum web deploy | builder sh -c 'rm -rf /src && mkdir /src && tar x -C /src'
build() { builder docker build --progress=plain -t "remote-agents/$1:$TAG" -f "/src/deploy/images/$2" ${3:+--build-arg "$3"} /src >"$DIR/build.log" 2>&1 || { tail -30 "$DIR/build.log"; exit 1; }; }
for cmd in controlplane relay egress; do build "$cmd" go.Dockerfile "CMD=$cmd"; done
build web web.Dockerfile
build sandbox sandbox.Dockerfile
build dockerd dockerd.Dockerfile
build agent-claude agent-claude.Dockerfile
build agent-opencode agent-opencode.Dockerfile
builder docker save $(for i in controlplane relay egress web sandbox dockerd agent-claude agent-opencode; do echo "remote-agents/$i:$TAG"; done) \
  | k3s ctr -n k8s.io images import - >/dev/null
# O disco do construtor cresceria a cada versão. O fstrim devolve o espaço ao host.
builder sh -c 'docker image prune -af && docker builder prune -f --max-used-space 5GB && fstrim /var/lib/docker' >"$DIR/prune.log" 2>&1 \
  || { echo "aviso: não foi possível limpar o disco do construtor" >&2; tail -3 "$DIR/prune.log" >&2; }
kubectl -n ra-build delete pod builder --grace-period=20 >/dev/null   # libera a memória
fi

# As imagens só existem aqui: com o disco cheio, o kubelet apagaria as que nenhum
# pod usa no momento, e a próxima sandbox não iniciaria. "pinned" impede isso.
# Sandboxes suspensas continuam precisando da imagem com que nasceram.
keep_images() {
  for i in controlplane relay egress web sandbox dockerd agent-claude agent-opencode; do echo "docker.io/remote-agents/$i:$TAG"; done
  kubectl get statefulsets -A -o jsonpath='{range .items[*]}{range .spec.template.spec.initContainers[*]}{.image}{"\n"}{end}{range .spec.template.spec.containers[*]}{.image}{"\n"}{end}{end}' \
    | sed -n 's#^\(docker.io/\)\{0,1\}remote-agents/#docker.io/remote-agents/#p'
}
keep_images | sort -u > "$DIR/keep"
while read -r image; do
  k3s ctr -n k8s.io images label "$image" io.cri-containerd.pinned=pinned >/dev/null || echo "aviso: falta a imagem $image" >&2
done < "$DIR/keep"
# As versões antigas que nenhuma sandbox usa sairiam só com o disco quase cheio.
k3s ctr -n k8s.io images ls -q | grep '^docker.io/remote-agents/' | grep -vxFf "$DIR/keep" \
  | xargs -r k3s ctr -n k8s.io images rm >/dev/null || echo "aviso: imagens antigas não removidas" >&2

# --- segredos, gerados uma vez só e guardados no cluster
for ns in ra-control ra-data; do kubectl create namespace "$ns" --dry-run=client -o yaml | apply; done
if ! kubectl -n ra-control get secret remote-agents >/dev/null 2>&1; then
  umask 077
  openssl rand -hex 24 | tr -d '\n' > "$DIR/pg"
  openssl rand -hex 32 | tr -d '\n' > "$DIR/agent"
  openssl rand -hex 32 | tr -d '\n' > "$DIR/relay"
  printf 'postgres://postgres:%s@postgres.ra-data:5432/postgres?sslmode=disable' "$(cat "$DIR/pg")" > "$DIR/url"
  kubectl -n ra-data create secret generic postgres --from-file password="$DIR/pg" --dry-run=client -o yaml | apply
  kubectl -n ra-control create secret generic remote-agents --from-file AGENT_KEY="$DIR/agent" \
    --from-file RELAY_API_TOKEN="$DIR/relay" --from-file CP_DATABASE_URL="$DIR/url"
fi
if ! kubectl -n ra-control get secret relay-tls >/dev/null 2>&1; then
  openssl req -x509 -newkey rsa:2048 -nodes -days 90 -subj /CN=relay -addext "subjectAltName=DNS:relay.ra-control.svc" \
    -keyout "$DIR/tls.key" -out "$DIR/tls.crt" 2>/dev/null
  kubectl -n ra-control create secret generic relay-tls --from-file "$DIR/tls.crt" --from-file "$DIR/tls.key" --from-file ca.crt="$DIR/tls.crt"
fi

# --- plataforma
kubectl apply -f deploy/vm/postgres.yaml >/dev/null
kubectl -n ra-data rollout status deploy/postgres --timeout 180s
set --
# Deixado pelo public.sh: endereço, login e cofre.
[ ! -f /var/lib/remote-agents/values.yaml ] || set -- -f /var/lib/remote-agents/values.yaml
for i in controlplane relay egress web sandbox dockerd; do set -- "$@" --set "images.$i=remote-agents/$i:$TAG"; done
REGISTRY=10.43.250.250:5000
# Os agentes da plataforma são volumes de imagem: o kubelet os baixa do registry
# do cluster, o único que a política de admissão aceita.
for i in claude opencode; do set -- "$@" --set "images.agents.$i=$REGISTRY/remote-agents/agent-$i:$TAG"; done
to_registry() {
  k3s ctr -n k8s.io images rm "$2" >/dev/null 2>&1 || true
  k3s ctr -n k8s.io images convert --platform linux/amd64 "docker.io/remote-agents/$1:$TAG" "$2" >/dev/null
  k3s ctr -n k8s.io images push --plain-http "$2" >"$DIR/push.log" 2>&1 \
    || { echo "aviso: $1 não foi ao registry" >&2; tail -3 "$DIR/push.log" >&2; }
  k3s ctr -n k8s.io images rm "$2" >/dev/null
}
# Antes do helm: o control plane novo já monta estas imagens nas sandboxes.
for i in claude opencode; do to_registry "agent-$i" "$REGISTRY/remote-agents/agent-$i:$TAG"; done
helm upgrade --install remote-agents deploy/helm/remote-agents -n ra-control -f deploy/vm/values.yaml "$@" --set-json "egress.blockedCIDRs=$BLOCKED" --wait --timeout 5m

# A imagem base vai também ao registry do cluster: o build de blueprints parte
# dela (FROM), e o dockerd de build a busca lá, como espelho do Docker Hub.
# Só a plataforma da VM: o índice que o build gera cita atestados que o import
# não traz, e o registry recusaria o envio.
to_registry sandbox "$REGISTRY/remote-agents/sandbox:$TAG"

# Só depois da troca: até aqui, a versão anterior ainda estava no ar.
k3s ctr -n k8s.io images ls -q 'name~=^docker.io/remote-agents/' | grep -vxFf "$DIR/keep" | while read -r image; do
  k3s ctr -n k8s.io images rm "$image" >/dev/null
done

# A interface só escuta em localhost: chega-se a ela pelo túnel (vm.sh tunnel).
cat > /etc/systemd/system/ra-web.service <<'U'
[Unit]
Description=Interface do Remote Agents em localhost:8443, para o túnel SSH
After=k3s.service
[Service]
Environment=KUBECONFIG=/etc/rancher/k3s/k3s.yaml
ExecStart=/usr/local/bin/kubectl -n ra-control port-forward --address 127.0.0.1 svc/web 8443:80
Restart=always
RestartSec=3
[Install]
WantedBy=multi-user.target
U
systemctl daemon-reload
systemctl enable ra-web.service
systemctl restart ra-web.service
kubectl -n ra-control get pods
