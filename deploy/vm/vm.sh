#!/bin/sh
# Liga, desliga e acessa a VM de teste na Magalu Cloud. Requer mgc autenticado.
# Variáveis: VM_NAME, VM_REGION, VM_USER, VM_PORTS (portas do túnel).
set -eu
VM_NAME="${VM_NAME:-remote-agents-teste}"
VM_REGION="${VM_REGION:-br-se1}"
VM_USER="${VM_USER:-ubuntu}"
VM_PORTS="${VM_PORTS:-8443}"
HERE="$(dirname "$0")"

die() { echo "erro: $*" >&2; exit 1; }

instances() { mgc virtual-machine instances "$@" --region "$VM_REGION" -r -o json; }

# vm_field id|state|ip: lê um campo da VM pelo nome exato.
vm_field() {
  instances list --expand network 2>/dev/null | python3 -I -c '
import ipaddress, json, sys

def public_ips(node, key=""):
    if isinstance(node, dict):
        for k, v in node.items():
            yield from public_ips(v, k)
    elif isinstance(node, list):
        for v in node:
            yield from public_ips(v, key)
    elif isinstance(node, str) and "public" in key:
        try:
            if ipaddress.ip_address(node).version == 4:
                yield node
        except ValueError:
            pass

name, field = sys.argv[1:]
try:
    found = [i for i in json.load(sys.stdin)["instances"] if i.get("name") == name]
except (ValueError, KeyError, TypeError):
    sys.exit("erro: a Magalu não respondeu; rode: mgc auth login")
if len(found) != 1:
    sys.exit(f"erro: esperava 1 VM chamada {name}, achei {len(found)}")
vm = found[0]
value = next(public_ips(vm), "") if field == "ip" else vm.get(field) or ""
if not value:
    sys.exit(f"erro: a VM não informou {field}")
print(value)
' "$VM_NAME" "$1"
}

wait_state() {
  tries=0
  while state="$(vm_field state)" && [ "$state" != "$1" ]; do
    tries=$((tries + 1))
    [ "$tries" -lt 60 ] || die "a VM continua em '$state' (esperado: $1). Confira no painel: pode haver cobrança"
    sleep 5
  done
  [ "$state" = "$1" ] || die "não consegui conferir o estado da VM; veja no painel"
}

remote() { ip="$(vm_field ip)"; ssh "$@" "$VM_USER@$ip"; }

cmd_up() {
  state="$(vm_field state)"
  if [ "$state" != running ]; then
    id="$(vm_field id)"
    instances start "$id" >/dev/null
    wait_state running
  fi
  echo "ligada"
}

cmd_down() {
  state="$(vm_field state)"
  if [ "$state" != stopped ]; then
    id="$(vm_field id)"
    instances stop "$id" >/dev/null
    wait_state stopped
  fi
  echo "desligada"
}

cmd_tunnel() {
  set -- -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30
  for port in $VM_PORTS; do set -- "$@" -L "127.0.0.1:$port:127.0.0.1:$port"; done
  echo "túnel aberto em localhost (portas: $VM_PORTS); Ctrl+C fecha"
  remote "$@"
}

cmd_keep() {
  case "${1:-}" in ''|*[!0-9]*) die "uso: vm.sh keep <horas, até 24>" ;; esac
  [ "$1" -le 24 ] || die "o máximo é 24 horas"
  ip="$(vm_field ip)"
  ssh "$VM_USER@$ip" "echo \$((\$(date +%s) + $1 * 3600)) | sudo tee /var/lib/vm-idle/keep-until >/dev/null"
  echo "desligamento automático suspenso por $1 h"
}

cmd_install() {
  ip="$(vm_field ip)"
  dir="$(ssh "$VM_USER@$ip" mktemp -d)"
  scp -q "$HERE/idle-check.sh" "$HERE/install-idle.sh" "$VM_USER@$ip:$dir/"
  ssh "$VM_USER@$ip" "sudo sh '$dir/install-idle.sh'; rc=\$?; rm -r '$dir'; exit \$rc"
}

case "${1:-}" in
  up) cmd_up ;;
  down) cmd_down ;;
  status) vm_field state ;;
  ssh) remote ;;
  tunnel) cmd_tunnel ;;
  keep) cmd_keep "${2:-}" ;;
  install) cmd_install ;;
  *) die "uso: vm.sh up|down|status|ssh|tunnel|keep <horas>|install" ;;
esac
