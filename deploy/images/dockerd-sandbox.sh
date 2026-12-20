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
exec dockerd-entrypoint.sh dockerd --host=unix:///run/docker/docker.sock --group=1000 --mtu="$mtu"
