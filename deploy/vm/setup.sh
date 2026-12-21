#!/bin/sh
# Prepara a VM de teste: k3s, Calico, Helm e Kata Containers. Roda como root; pode repetir.
set -eu
K3S_VERSION="${K3S_VERSION:-v1.37.4+k3s1}"
KATA_VERSION="${KATA_VERSION:-4.4.0}"
CALICO_VERSION="${CALICO_VERSION:-v3.33.1}"
HELM_VERSION="${HELM_VERSION:-v3.19.0}"
LVM_CSI_VERSION="${LVM_CSI_VERSION:-1.10.1}"
SANDBOX_DISK_GB="${SANDBOX_DISK_GB:-60}" # reservado para os volumes das sandboxes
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

# As atualizações automáticas de segurança continuam, mas sem reiniciar o k3s a
# cada pacote: numa atualização grande, o needrestart o reiniciou dezenas de
# vezes e derrubou a instalação que rodava ao mesmo tempo. O k3s pega as
# bibliotecas novas no próximo boot.
mkdir -p /etc/needrestart/conf.d
cat > /etc/needrestart/conf.d/remote-agents.conf <<'U'
$nrconf{override_rc}{qr(^k3s)} = 0;
U

# A memória das microVMs fica em /dev/shm, que por padrão tem metade da RAM: cheio,
# ele trava todas as microVMs do host. Quem impede a soma de passar da RAM é o
# cluster, que reserva a memória inteira de cada sandbox; daí a parte do sistema.
cat > /etc/systemd/system/ra-shm.service <<'U'
[Unit]
Description=Espaço para a memória das microVMs
Before=k3s.service
[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/bin/mount -o remount,size=100%% /dev/shm
[Install]
WantedBy=multi-user.target
U
systemctl daemon-reload
systemctl enable --now ra-shm.service
mkdir -p /etc/rancher/k3s/config.yaml.d
echo 'kubelet-arg: ["system-reserved=memory=1536Mi"]' > /etc/rancher/k3s/config.yaml.d/ra.yaml
# O registry do cluster (registry.clusterIP do chart) não tem TLS: o containerd
# baixa dele por HTTP as imagens construídas dos blueprints.
REGISTRY=10.43.250.250:5000
if ! grep -qF "$REGISTRY" /etc/rancher/k3s/registries.yaml 2>/dev/null; then
  printf 'mirrors:\n  "%s":\n    endpoint: ["http://%s"]\n' "$REGISTRY" "$REGISTRY" > /etc/rancher/k3s/registries.yaml
fi

# Sem Traefik nem balanceador: nada é publicado, o acesso é por túnel SSH.
if ! k3s --version 2>/dev/null | grep -qF "$K3S_VERSION"; then
  curl -sfL https://get.k3s.io -o /tmp/k3s-install.sh
  INSTALL_K3S_VERSION="$K3S_VERSION" sh /tmp/k3s-install.sh server \
    --flannel-backend none --disable-network-policy --cluster-cidr 10.42.0.0/16 \
    --disable traefik --disable servicelb --write-kubeconfig-mode 600 --secrets-encryption
  rm /tmp/k3s-install.sh
fi
until kubectl get nodes >/dev/null 2>&1; do sleep 2; done
# Numa instalação antiga, a reserva de memória só vale depois de reiniciar.
for conf in /etc/rancher/k3s/config.yaml.d/ra.yaml /etc/rancher/k3s/registries.yaml; do
  if [ "$conf" -nt /proc/"$(systemctl show -p MainPID --value k3s)" ]; then systemctl restart k3s; break; fi
done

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

# O disco padrão do k3s é uma pasta do host, sem limite: uma sandbox encheria o
# disco de todas. Aqui cada volume é um disco LVM limitado ao tamanho pedido, que
# só ocupa o que for gravado, dentro de um espaço já reservado. A soma dos limites
# pode passar do espaço; sem folga para mais um volume, o cluster não o cria.
mkdir -p /var/lib/ra-disks
if [ ! -f /var/lib/ra-disks/sandboxes.img ]; then
  fallocate -l "${SANDBOX_DISK_GB}G" /var/lib/ra-disks/sandboxes.img.new
  mv /var/lib/ra-disks/sandboxes.img.new /var/lib/ra-disks/sandboxes.img
fi
cat > /usr/local/sbin/ra-disks <<'U'
#!/bin/sh
set -eu
# O driver roda num container sem acesso aos módulos do kernel.
modprobe -a dm_thin_pool dm_snapshot
img=/var/lib/ra-disks/sandboxes.img
dev="$(losetup -j "$img" | cut -d: -f1 | head -1)"
[ -n "$dev" ] || dev="$(losetup -f --show --direct-io=on "$img")"
# Formatar ou apagar um volume devolveria o espaço ao host, e a reserva sumiria.
echo 0 > "/sys/block/$(basename "$dev")/queue/discard_max_bytes"
fallocate -l "$(stat -c %s "$img")" "$img"
vgs ra-sandboxes >/dev/null 2>&1 || { [ -z "$(blkid -p -o value -s TYPE "$dev")" ] && vgcreate -q ra-sandboxes "$dev"; }
vgchange -q -ay ra-sandboxes
# O driver apaga o espaço quando o último volume sai, e recriaria um menor: um
# volume mínimo, que nunca sai, impede isso.
lvs ra-sandboxes/ra-sandboxes_thinpool >/dev/null 2>&1 || lvcreate -y -q -l 95%FREE \
  --chunksize 64k -T ra-sandboxes/ra-sandboxes_thinpool
lvs ra-sandboxes/ra-keep >/dev/null 2>&1 || lvcreate -y -q -V 4M --thinpool ra-sandboxes_thinpool -n ra-keep ra-sandboxes
U
chmod 755 /usr/local/sbin/ra-disks
cat > /etc/systemd/system/ra-disks.service <<'U'
[Unit]
Description=Discos das sandboxes
After=local-fs.target
Before=k3s.service
[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/sbin/ra-disks
[Install]
WantedBy=multi-user.target
U
systemctl daemon-reload
systemctl enable ra-disks.service
systemctl restart ra-disks.service
helm upgrade --install lvm-localpv lvm-localpv --repo https://openebs.github.io/lvm-localpv \
  --version "$LVM_CSI_VERSION" -n kube-system --wait --timeout 5m \
  --set lvmNode.kubeletDir=/var/lib/kubelet/ --set analytics.enabled=false
# "shared": o volume do login é usado por todas as sandboxes da pessoa.
# Os parâmetros não podem mudar numa classe existente; recriá-la não mexe nos volumes.
[ "$(kubectl get storageclass ra-sandboxes -o jsonpath='{.parameters.thinProvision}' 2>/dev/null)" = yes ] \
  || kubectl delete storageclass ra-sandboxes --ignore-not-found
kubectl apply -f - <<'Y'
apiVersion: snapshot.storage.k8s.io/v1
kind: VolumeSnapshotClass
metadata: { name: ra-sandboxes }
driver: local.csi.openebs.io
deletionPolicy: Delete
---
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: { name: ra-sandboxes }
provisioner: local.csi.openebs.io
volumeBindingMode: WaitForFirstConsumer
parameters: { storage: lvm, volgroup: ra-sandboxes, fsType: ext4, shared: "yes", thinProvision: "yes" }
Y

# Só o QEMU; o chart cria a RuntimeClass "kata", usada pelas sandboxes.
helm upgrade --install kata-deploy oci://ghcr.io/kata-containers/kata-deploy-charts/kata-deploy \
  --version "$KATA_VERSION" -n kube-system --wait --wait-for-jobs --timeout 15m \
  --set k8sDistribution=k3s --set shims.disableAll=true --set shims.qemu-runtime-rs.enabled=true \
  --set runtimeClasses.createDefault=true
until kubectl get nodes 2>/dev/null | grep -qw Ready; do sleep 2; done
kubectl get nodes -o wide
kubectl get runtimeclass
