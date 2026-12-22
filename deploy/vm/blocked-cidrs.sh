#!/bin/sh
# Escreve, em JSON, as redes que o proxy de saída não pode alcançar. Soma:
#   - as de values.yaml (faixas privadas usuais);
#   - as de BLOCKED_CIDRS, separadas por espaço ou vírgula;
#   - as que a instalação atual já bloqueia, para uma atualização nunca liberar nada;
#   - as redes em que a própria VM está, onde pode haver outras máquinas.
# Se alguma consulta falhar, termina com erro em vez de devolver uma lista menor.
set -eu
die() { echo "erro: $*" >&2; exit 1; }
base="$(sed -n 's/^ *blockedCIDRs: \[\(.*\)\].*/\1/p' "$(dirname "$0")/values.yaml")"
[ -n "$base" ] || die "blockedCIDRs não encontrado em values.yaml"
# O install.sh passa esta lista por cima dos arquivos de valores: uma rede
# declarada ali seria ignorada sem aviso.
LOCAL_VALUES="${LOCAL_VALUES:-/var/lib/remote-agents/values.yaml}"
[ ! -f "$LOCAL_VALUES" ] || ! grep -q '^[^#]*blockedCIDRs' "$LOCAL_VALUES" \
  || die "$LOCAL_VALUES define blockedCIDRs, que seria ignorado; tire de lá e informe as redes em BLOCKED_CIDRS"
current='{}'
release="$(helm list -n ra-control -a -q -f '^remote-agents$')" || die "não consegui consultar a instalação atual"
[ -z "$release" ] || current="$(helm get values remote-agents -n ra-control -o json)" || die "não consegui ler os valores da instalação atual"
routes="$(ip -4 route show proto kernel scope link)" || die "não consegui listar as redes da VM"
connected="$(echo "$routes" | awk '{print $1}')"
printf '%s' "$current" | python3 -I -c '
import ipaddress, json, sys
nets = " ".join(sys.argv[1:]).replace(",", " ").split()
nets += ((json.load(sys.stdin) or {}).get("egress") or {}).get("blockedCIDRs") or []
try:
    nets = [ipaddress.IPv4Network(n, strict=False) for n in nets]
except ValueError as e:
    sys.exit(f"erro: rede inválida em blockedCIDRs: {e}")
print(json.dumps([str(n) for n in ipaddress.collapse_addresses(nets)]))
' "$base" "${BLOCKED_CIDRS:-}" "$connected"
