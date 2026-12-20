#!/bin/sh
# Instala o desligamento automático na VM. Roda como root, ao lado de idle-check.sh.
set -eu
install -m 0755 "$(dirname "$0")/idle-check.sh" /usr/local/sbin/vm-idle-check
install -d -m 0755 /var/lib/vm-idle

cat > /etc/systemd/system/vm-idle.service <<'U'
[Unit]
Description=Desliga a VM de teste quando ninguém a usa
[Service]
Type=oneshot
ExecStart=/usr/local/sbin/vm-idle-check
U
cat > /etc/systemd/system/vm-idle.timer <<'U'
[Unit]
Description=Confere a cada 5 minutos se a VM de teste está em uso
[Timer]
OnBootSec=5min
OnUnitActiveSec=5min
[Install]
WantedBy=timers.target
U
# Encerra em ~5 min a sessão de um computador que dormiu ou perdeu a rede.
cat > /etc/ssh/sshd_config.d/60-vm-idle.conf <<'U'
ClientAliveInterval 60
ClientAliveCountMax 5
U
sshd -t
systemctl reload ssh
systemctl daemon-reload
systemctl enable --now vm-idle.timer
systemctl list-timers vm-idle.timer --no-pager
