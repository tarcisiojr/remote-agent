#!/bin/sh
# Testa o desligamento automático e o vm.sh com comandos simulados (sem nuvem).
set -eu
HERE="$(cd "$(dirname "$0")" && pwd)"
T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT
mkdir "$T/bin"
export T PATH="$T/bin:$PATH" ACTIVE_FILE="$T/active" KEEP_FILE="$T/keep" UPTIME_FILE="$T/uptime"

cat > "$T/bin/loginctl" <<'F'
#!/bin/sh
case "$1" in
  list-sessions) [ ! -s "$T/session" ] || echo "7 1000 ubuntu" ;;
  show-session) cat "$T/session" ;;
esac
F
printf '#!/bin/sh\ncat "$T/web" 2>/dev/null || true\n' > "$T/bin/ss"
printf '#!/bin/sh\necho "$*" >> "$T/power"\n' > "$T/bin/systemctl"
cat > "$T/bin/mgc" <<'F'
#!/bin/sh
case "$3" in
  list) printf '{"instances":[{"id":"abc","name":"%s","state":"%s","network":{"interfaces":[{"ip_addresses":{"private_ipv4":"10.0.0.2"},"associated_public_ipv4":"203.0.113.9"}]}}]}' "$(cat "$T/name")" "$(cat "$T/state")" ;;
  start) echo running > "$T/state"; echo "start $4" >> "$T/calls" ;;
  stop) echo stopped > "$T/state"; echo "stop $4" >> "$T/calls" ;;
esac
F
printf '#!/bin/sh\necho "$*" > "$T/ssh"\n' > "$T/bin/ssh"
chmod +x "$T"/bin/*

now="$(date +%s)"
# idle_case <descrição> <on|off> <min. sem uso ou ''> <uptime s> <sessão> <keep epoch>
idle_case() {
  rm -f "$T/power" "$ACTIVE_FILE"
  [ -z "$3" ] || echo $((now - $3 * 60)) > "$ACTIVE_FILE"
  echo "$4.10 1.0" > "$UPTIME_FILE"; echo "$5" > "$T/session"; [ -n "$5" ] || : > "$T/session"
  echo "$6" > "$KEEP_FILE"
  sh "$HERE/idle-check.sh" >/dev/null
  got=on; [ ! -f "$T/power" ] || got=off
  [ "$got" = "$2" ] || { echo "FALHOU: $1 (esperado $2, veio $got)"; exit 1; }
  echo "ok: $1"
}
live="Remote=yes State=active"
idle_case "primeira checagem após ligar"          on  ""  300   ""  ""
idle_case "sem uso há 10 min"                     on  10  3600  ""  ""
idle_case "sem uso há 31 min"                     off 31  3600  ""  ""
idle_case "SSH ou túnel aberto"                   on  90  3600  "$live" ""
idle_case "sessão SSH encerrando não conta"       off 90  3600  "Remote=yes State=closing" ""
idle_case "sessão local não conta"                off 90  3600  "Remote=no State=active" ""
echo "0 0 10.0.0.2:443 198.51.100.7:5000" > "$T/web"
idle_case "interface aberta no navegador"         on  90  3600  ""  ""
idle_case "aba esquecida além do limite"          off 0   36001 ""  ""
rm "$T/web"
idle_case "túnel esquecido além do limite"        off 0   36001 "$live" ""
idle_case "mantida a pedido, mesmo no limite"     on  90  99999 ""  $((now + 600))
idle_case "pedido vencido"                        off 90  3600  ""  $((now - 600))
idle_case "pedido inválido é ignorado"            off 90  3600  ""  "abc"

check() { [ "$2" = "$3" ] || { echo "FALHOU: $1 (esperado '$3', veio '$2')"; exit 1; }; echo "ok: $1"; }
vm() { sh "$HERE/vm.sh" "$@"; }
echo poc-remote-agent > "$T/name"; echo stopped > "$T/state"
check "up liga"              "$(vm up)" ligada
check "up repetido não liga" "$(vm up; cat "$T/calls")" "ligada
start abc"
check "down desliga"         "$(vm down)" desligada
check "status"               "$(vm status)" stopped
vm tunnel >/dev/null
check "túnel só em localhost, no IP público" "$(grep -c -- '-L 127.0.0.1:8443:127.0.0.1:8443 ubuntu@203.0.113.9' "$T/ssh")" 1
echo outra-vm > "$T/name"
if vm down 2>/dev/null; then echo "FALHOU: mexeu em outra VM"; exit 1; fi
check "não mexe em VM de outro nome" "$(tail -1 "$T/calls")" "stop abc"
if vm keep 25 2>/dev/null; then echo "FALHOU: keep aceitou 25"; exit 1; fi
echo "ok: keep limita a 24 h"
