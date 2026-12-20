#!/bin/sh
# Prepara a VM de teste: k3s, Calico, Helm e Kata Containers. Roda como root; pode repetir.
set -eu
K3S_VERSION="${K3S_VERSION:-v1.37.4+k3s1}"
KATA_VERSION="${KATA_VERSION:-4.4.0}"
CALICO_VERSION="${CALICO_VERSION:-v3.33.1}"
HELM_VERSION="${HELM_VERSION:-v3.19.0}"
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml

[ -e /dev/kvm ] || { echo "erro: esta máquina não aceita microVMs (/dev/kvm ausente)" >&2; exit 1; }

# O cluster é só IPv4, e as políticas de rede também. Mas toda interface ganha um
# endereço IPv6 local, por onde root numa microVM alcançaria o SSH e a API do
# cluster no host. Nada em IPv6 sai dos pods.
cat > /etc/systemd/system/pods-sem-ipv6.service <<'U'
[Unit]
Description=Descarta todo IPv6 vindo dos pods
Before=k3s.service ssh.service
[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f /etc/pods-sem-ipv6.nft
[Install]
WantedBy=multi-user.target
U
cat > /etc/pods-sem-ipv6.nft <<'U'
table ip6 pods_sem_ipv6
delete table ip6 pods_sem_ipv6
table ip6 pods_sem_ipv6 {
  chain prerouting {
    type filter hook prerouting priority raw; policy accept;
    iifname "cali*" counter drop
  }
}
U
systemctl daemon-reload
systemctl enable pods-sem-ipv6.service
systemctl restart pods-sem-ipv6.service

# Sem Traefik nem balanceador: nada é publicado, o acesso é por túnel SSH.
if ! k3s --version 2>/dev/null | grep -qF "$K3S_VERSION"; then
  curl -sfL https://get.k3s.io -o /tmp/k3s-install.sh
  INSTALL_K3S_VERSION="$K3S_VERSION" sh /tmp/k3s-install.sh server \
    --flannel-backend none --disable-network-policy --cluster-cidr 10.42.0.0/16 \
    --disable traefik --disable servicelb --write-kubeconfig-mode 600 --secrets-encryption
  rm /tmp/k3s-install.sh
fi
until kubectl get nodes >/dev/null 2>&1; do sleep 2; done

# Calico, e não a rede padrão do k3s: nela os pods dividem uma rede local, e root
# numa microVM consegue forjar o endereço do proxy ou do control plane. No
# Calico cada pod tem uma ligação própria e a origem forjada é descartada.
if ! kubectl get installation default >/dev/null 2>&1; then
  manifests="https://raw.githubusercontent.com/projectcalico/calico/$CALICO_VERSION/manifests"
  kubectl apply --server-side -f "$manifests/operator-crds.yaml" >/dev/null
  kubectl apply --server-side -f "$manifests/tigera-operator.yaml" >/dev/null
  until kubectl get crd installations.operator.tigera.io >/dev/null 2>&1; do sleep 2; done
  kubectl apply -f - <<'Y'
apiVersion: operator.tigera.io/v1
kind: Installation
metadata: { name: default }
spec:
  calicoNetwork:
    bgp: Disabled
    ipPools: [{ cidr: 10.42.0.0/16, encapsulation: VXLANCrossSubnet, natOutgoing: Enabled }]
Y
fi
until kubectl get nodes 2>/dev/null | grep -qw Ready; do sleep 2; done

if ! helm version --short 2>/dev/null | grep -qF "$HELM_VERSION"; then
  dir="$(mktemp -d)"
  file="helm-$HELM_VERSION-linux-amd64.tar.gz"
  curl -sfL "https://get.helm.sh/$file" -o "$dir/$file"
  (cd "$dir" && curl -sfL "https://get.helm.sh/$file.sha256sum" | sha256sum -c - && tar xzf "$file")
  install -m 0755 "$dir/linux-amd64/helm" /usr/local/bin/helm
  rm -r "$dir"
fi

# Só o QEMU; o chart cria a RuntimeClass "kata", usada pelas sandboxes.
helm upgrade --install kata-deploy oci://ghcr.io/kata-containers/kata-deploy-charts/kata-deploy \
  --version "$KATA_VERSION" -n kube-system --wait --wait-for-jobs --timeout 15m \
  --set k8sDistribution=k3s --set shims.disableAll=true --set shims.qemu-runtime-rs.enabled=true \
  --set runtimeClasses.createDefault=true
until kubectl get nodes 2>/dev/null | grep -qw Ready; do sleep 2; done
kubectl get nodes -o wide
kubectl get runtimeclass
