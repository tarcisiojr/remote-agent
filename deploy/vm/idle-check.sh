#!/bin/sh
# Desliga a VM de teste quando ninguém a usa. Roda a cada 5 minutos (systemd timer).
# "Em uso" = há sessão SSH autenticada (o túnel conta) ou a interface aberta no
# navegador, se a VM é pública. O limite de horas ligada protege contra um túnel
# ou uma aba esquecidos.
set -eu
IDLE_MIN="${IDLE_MIN:-30}"
MAX_HOURS="${MAX_HOURS:-10}"
ACTIVE_FILE="${ACTIVE_FILE:-/run/vm-idle-last-active}"   # some a cada boot
KEEP_FILE="${KEEP_FILE:-/var/lib/vm-idle/keep-until}"
UPTIME_FILE="${UPTIME_FILE:-/proc/uptime}"

# Lê um instante (epoch) de um arquivo; ausente ou inválido vira 0.
read_epoch() {
  value="$(cat "$1" 2>/dev/null || true)"
  case "$value" in ''|*[!0-9]*) echo 0 ;; *) echo "$value" ;; esac
}

has_ssh_session() {
  for id in $(loginctl list-sessions --no-legend | awk '{print $1}'); do
    props="$(loginctl show-session "$id" -p Remote -p State 2>/dev/null || true)"
    case "$props" in *State=closing*) continue ;; esac
    case "$props" in *Remote=yes*) return 0 ;; esac
  done
  return 1
}

# A interface aberta mantém a conexão; varreduras da internet duram segundos.
has_browser() { [ -n "$(ss -Htn state established "( sport = :443 )" 2>/dev/null)" ]; }

power_off() {
  echo "desligando: $1"
  systemctl poweroff
  exit 0
}

now="$(date +%s)"
if [ "$(read_epoch "$KEEP_FILE")" -gt "$now" ]; then
  echo "$now" > "$ACTIVE_FILE"
  echo "mantida ligada a pedido"
  exit 0
fi

uptime_s="$(cut -d. -f1 "$UPTIME_FILE")"
[ "$uptime_s" -lt $((MAX_HOURS * 3600)) ] || power_off "ligada há mais de ${MAX_HOURS}h"

if has_ssh_session || has_browser || [ ! -f "$ACTIVE_FILE" ]; then
  echo "$now" > "$ACTIVE_FILE"
  exit 0
fi
idle_s=$((now - $(read_epoch "$ACTIVE_FILE")))
[ "$idle_s" -lt $((IDLE_MIN * 60)) ] || power_off "sem uso há $((idle_s / 60)) min"
