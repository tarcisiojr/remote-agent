#!/bin/sh
# Prova num cluster kind descartável que ele só aceita as imagens assinadas
# (imageSignatures do chart), com o Kyverno de verdade e um Sigstore de mentira
# (sigstore.py). Não usa nenhuma versão publicada. KEEP=1 mantém o cluster no final, para
# olhar: apague-o antes de rodar de novo, porque a política dele recusa o começo do teste.
set -eu
KYVERNO=3.10.0 # a versão do chart dele; é a que o guia recomenda
CLUSTER=remote-agents-signatures
REGISTRY=10.96.250.250:5000 # registry.clusterIP de test-signatures-values.yaml
. deploy/k8s/cluster.sh
# Os repositórios do seu Helm não entram no teste.
export HELM_REPOSITORY_CONFIG="$DIR/helm/repositories.yaml" HELM_REPOSITORY_CACHE="$DIR/helm"

create_cluster
NODE="$CLUSTER-control-plane"
# Numa rede que inspeciona o TLS, o nó também precisa da CA dela (deploy/certs).
for ca in deploy/certs/*.crt; do
  [ -f "$ca" ] || continue
  docker cp "$ca" "$NODE:/usr/local/share/ca-certificates/" >/dev/null
  docker exec "$NODE" sh -c 'update-ca-certificates >/dev/null 2>&1 && systemctl restart containerd'
done
# O nó baixa do registry do cluster sem TLS.
docker exec -i "$NODE" sh -c "mkdir -p /etc/containerd/certs.d/$REGISTRY && cat > /etc/containerd/certs.d/$REGISTRY/hosts.toml" <<Y
server = "http://$REGISTRY"
[host."http://$REGISTRY"]
  capabilities = ["pull", "resolve"]
Y
kubectl apply -f - <<'Y'
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata: { name: kata }
handler: runc
Y
BUSYBOX="$(sh scripts/release/tool.sh busybox)"
docker pull -q "$BUSYBOX" >/dev/null
docker save --platform "linux/$(docker version -f '{{.Server.Arch}}')" "$BUSYBOX" -o "$DIR/busybox.tar"

RA_TEST_DIR="$DIR" RA_TEST_REGISTRY="$REGISTRY" RA_TEST_KYVERNO="$KYVERNO" RA_TEST_BUSYBOX="$BUSYBOX" \
RA_TEST_REGISTRY_IMAGE="$(sh scripts/release/tool.sh registry)" python3 deploy/k8s/test-signatures.py
