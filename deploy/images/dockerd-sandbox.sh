#!/bin/sh
# Sobe o dockerd sobre um disco ext4 guardado no volume /disk: o overlayfs não
# funciona no virtiofs, por onde os volumes chegam à microVM.
set -eu
DISK=/disk/docker.img
LOOP=/dev/loop0

if [ ! -f "$DISK" ]; then
  # Arquivo esparso, um pouco menor que o volume. O mv no fim evita usar um
  # disco formatado pela metade.
  free_mb="$(df -Pm /disk | awk 'NR==2 {print $4}')"
  size_mb=$((free_mb * 95 / 100))
  [ "$size_mb" -le "${MAX_DISK_MB:-20480}" ] || size_mb="${MAX_DISK_MB:-20480}"
  rm -f "$DISK.new"
  truncate -s "${size_mb}M" "$DISK.new"
  mkfs.ext4 -q "$DISK.new"
  mv "$DISK.new" "$DISK"
fi
[ -b "$LOOP" ] || mknod -m 600 "$LOOP" b 7 0
losetup "$LOOP" "$DISK"
# Depois de uma parada brusca o ext4 pode precisar de reparo (1 = corrigido).
e2fsck -p "$LOOP" || [ $? -eq 1 ]
mkdir -p /var/lib/docker
mount -t ext4 "$LOOP" /var/lib/docker

# O MTU da rede do cluster costuma ser menor que o padrão do Docker.
mtu="$(cat /sys/class/net/eth0/mtu 2>/dev/null || echo 1400)"
rm -f /run/docker/docker.sock
# A sandbox não tem DNS: o resolv.conf aponta para 127.0.0.1. Nesse caso, sem
# --dns, o Docker tentaria o 8.8.8.8 e cada consulta esperaria o bloqueio; assim
# ela falha na hora. Nomes do compose continuam valendo.
dns=
if grep -q '^nameserver 127.0.0.1$' /etc/resolv.conf; then dns=--dns=127.0.0.1; fi
# Só o pod que constrói blueprints recebe INSECURE_REGISTRY: o registry do
# cluster não tem TLS e só esses pods o alcançam. Como espelho do Docker Hub,
# ele entrega a imagem base da plataforma ao FROM, sem sair do cluster.
registry=
rm -f /run/docker/registry-closed
if [ -n "${INSECURE_REGISTRY:-}" ]; then
  registry="--insecure-registry=$INSECURE_REGISTRY --registry-mirror=http://$INSECURE_REGISTRY"
  # Os passos RUN do Dockerfile não podem falar com o registry: sobrescreveriam
  # imagens de outras pessoas. Só o próprio dockerd baixa e envia (OUTPUT, não
  # FORWARD). O build espera o aviso; se a regra não entrar, ele não começa.
  (
    until iptables -L DOCKER-USER >/dev/null 2>&1; do sleep 1; done
    iptables -I DOCKER-USER -d "${INSECURE_REGISTRY%:*}" -j DROP
    touch /run/docker/registry-closed
  ) &
fi
# shellcheck disable=SC2086 # vazio não pode virar argumento
exec dockerd-entrypoint.sh dockerd --host=unix:///run/docker/docker.sock --group=1000 --mtu="$mtu" $dns $registry
