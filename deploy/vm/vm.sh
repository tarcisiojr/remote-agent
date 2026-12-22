#!/bin/sh
# Liga, desliga e acessa a VM de teste, em qualquer provedor ou hipervisor.
# Variáveis:
#   VM_SSH         destino do SSH: usuario@endereço ou um Host do ~/.ssh/config
#   VM_STATUS_CMD  comando que escreve "running" ou "stopped" (outro texto = em transição)
#   VM_START_CMD   comando que liga a VM
#   VM_STOP_CMD    comando que desliga a VM
#   VM_PORTS       portas do túnel (padrão: 8443)
set -eu
VM_PORTS="${VM_PORTS:-8443}"
HERE="$(dirname "$0")"

die() { echo "erro: $*" >&2; exit 1; }

# need <variável>...: confere tudo antes de agir.
need() {
  for var in "$@"; do
    eval "[ -n \"\${$var:-}\" ]" || die "defina $var (veja deploy/vm/README.md)"
  done
}

vm_state() {
  state="$(sh -c "$VM_STATUS_CMD")" || die "VM_STATUS_CMD falhou; não sei se a VM está ligada"
  [ -n "$state" ] || die "VM_STATUS_CMD não informou o estado da VM"
  echo "$state"
}

wait_state() {
  tries=0
  while state="$(vm_state)" && [ "$state" != "$1" ]; do
    tries=$((tries + 1))
    [ "$tries" -lt 60 ] || die "a VM continua em '$state' (esperado: $1; VM_STATUS_CMD precisa escrever running ou stopped). Confira no provedor: pode haver cobrança"
    sleep 5
  done
  [ "$state" = "$1" ] || die "não consegui conferir o estado da VM; veja no provedor"
}

cmd_up() {
  need VM_STATUS_CMD VM_START_CMD
  state="$(vm_state)"
  if [ "$state" != running ]; then
    sh -c "$VM_START_CMD" >/dev/null || die "VM_START_CMD falhou"
    wait_state running
  fi
  echo "ligada"
}

cmd_down() {
  need VM_STATUS_CMD VM_STOP_CMD
  state="$(vm_state)"
  if [ "$state" != stopped ]; then
    sh -c "$VM_STOP_CMD" >/dev/null || die "VM_STOP_CMD falhou: a VM pode continuar ligada"
    wait_state stopped
  fi
  echo "desligada"
}

cmd_tunnel() {
  need VM_SSH
  set -- -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30
  for port in $VM_PORTS; do set -- "$@" -L "127.0.0.1:$port:127.0.0.1:$port"; done
  echo "túnel aberto em localhost (portas: $VM_PORTS); Ctrl+C fecha"
  ssh "$@" "$VM_SSH"
}

cmd_keep() {
  case "${1:-}" in ''|*[!0-9]*|0?*) die "uso: vm.sh keep <horas, até 24>" ;; esac
  [ "$1" -le 24 ] || die "o máximo é 24 horas"
  need VM_SSH
  ssh "$VM_SSH" "echo \$((\$(date +%s) + $1 * 3600)) | sudo tee /var/lib/vm-idle/keep-until >/dev/null"
  echo "desligamento automático suspenso por $1 h"
}

cmd_install() {
  need VM_SSH
  dir="$(ssh "$VM_SSH" mktemp -d)"
  scp -q "$HERE/idle-check.sh" "$HERE/install-idle.sh" "$VM_SSH:$dir/"
  ssh "$VM_SSH" "sudo sh '$dir/install-idle.sh'; rc=\$?; rm -r '$dir'; exit \$rc"
}

case "${1:-}" in
  up) cmd_up ;;
  down) cmd_down ;;
  status) need VM_STATUS_CMD; vm_state ;;
  ssh) need VM_SSH; ssh "$VM_SSH" ;;
  tunnel) cmd_tunnel ;;
  keep) cmd_keep "${2:-}" ;;
  install) cmd_install ;;
  *) die "uso: vm.sh up|down|status|ssh|tunnel|keep <horas>|install" ;;
esac
