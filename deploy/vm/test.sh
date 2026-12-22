#!/bin/sh
# Testa o desligamento automático, o vm.sh e as redes bloqueadas com comandos
# simulados, sem VM nem provedor.
set -eu
HERE="$(cd "$(dirname "$0")" && pwd)"
T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT
mkdir "$T/bin"
unset VM_PORTS BLOCKED_CIDRS
export T LOCAL_VALUES="$T/values-local.yaml" PATH="$T/bin:$PATH" ACTIVE_FILE="$T/active" KEEP_FILE="$T/keep" UPTIME_FILE="$T/uptime"

cat > "$T/bin/loginctl" <<'F'
#!/bin/sh
case "$1" in
  list-sessions) [ ! -s "$T/session" ] || echo "7 1000 ubuntu" ;;
  show-session) cat "$T/session" ;;
esac
F
printf '#!/bin/sh\ncat "$T/web" 2>/dev/null || true\n' > "$T/bin/ss"
printf '#!/bin/sh\necho "$*" >> "$T/power"\n' > "$T/bin/systemctl"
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
fails() { # fails <descrição> <trecho do erro> <comando...>
  what="$1"; want="$2"; shift 2
  if "$@" >/dev/null 2>"$T/err"; then echo "FALHOU: $what (não deu erro)"; exit 1; fi
  grep -q -- "$want" "$T/err" || { echo "FALHOU: $what (erro: $(cat "$T/err"))"; exit 1; }
  echo "ok: $what"
}

# O provedor simulado: o estado num arquivo, e cada chamada anotada.
export VM_SSH=ubuntu@203.0.113.9 VM_STATUS_CMD='cat "$T/state"' \
  VM_START_CMD='echo running > "$T/state"; echo start >> "$T/calls"' \
  VM_STOP_CMD='echo stopped > "$T/state"; echo stop >> "$T/calls"'
echo stopped > "$T/state"
check "up liga"              "$(vm up)" ligada
check "up repetido não liga" "$(vm up; cat "$T/calls")" "ligada
start"
check "down desliga"         "$(vm down)" desligada
check "down repetido não desliga" "$(vm down; cat "$T/calls")" "desligada
start
stop"
check "status"               "$(vm status)" stopped
vm tunnel >/dev/null
check "túnel só em localhost, no destino do SSH" "$(grep -c -- '-L 127.0.0.1:8443:127.0.0.1:8443 ubuntu@203.0.113.9' "$T/ssh")" 1
vm keep 6 >/dev/null
check "keep grava o prazo na VM" "$(grep -c -- '^ubuntu@203.0.113.9 .*6 \* 3600.*keep-until' "$T/ssh")" 1
echo running > "$T/state"; : > "$T/calls"
fails "sem saber o estado, não desliga" "VM_STATUS_CMD falhou" env VM_STATUS_CMD=false sh "$HERE/vm.sh" down
fails "estado vazio é erro"      "não informou" env VM_STATUS_CMD=true sh "$HERE/vm.sh" down
fails "falta o comando de ligar" "defina VM_START_CMD" env VM_START_CMD= sh "$HERE/vm.sh" up
fails "falta o destino do SSH"   "defina VM_SSH" env VM_SSH= sh "$HERE/vm.sh" tunnel
check "nenhum erro chamou o provedor" "$(cat "$T/calls")" ""
fails "falha ao desligar não vira sucesso" "VM_STOP_CMD falhou" env VM_STOP_CMD=false sh "$HERE/vm.sh" down
fails "falha ao ligar não vira sucesso" "VM_START_CMD falhou" env VM_STATUS_CMD='echo stopped' VM_START_CMD=false sh "$HERE/vm.sh" up
fails "keep recusa zero à esquerda" "uso:" sh "$HERE/vm.sh" keep 08
fails "keep limita a 24 h" "24 horas" sh "$HERE/vm.sh" keep 25

# O provedor demora a mudar o estado: o vm.sh só responde depois de conferir.
printf '#!/bin/sh\necho "$FINAL" > "$T/state"\n' > "$T/bin/sleep"; chmod +x "$T/bin/sleep"
echo stopped > "$T/state"
check "up espera a VM ligar" "$(FINAL=running VM_START_CMD='echo starting > "$T/state"' vm up; cat "$T/state")" "ligada
running"
check "down espera a VM desligar" "$(FINAL=stopped VM_STOP_CMD='echo stopping > "$T/state"' vm down; cat "$T/state")" "desligada
stopped"

cat > "$T/bin/helm" <<'F'
#!/bin/sh
[ ! -f "$T/helm-fora" ] || exit 1
case "$1" in
  list) [ ! -f "$T/release" ] || echo remote-agents ;;
  get) [ ! -f "$T/get-falha" ] || exit 1; cat "$T/release" ;;
esac
F
printf '#!/bin/sh\necho "198.51.100.0/24 dev eth0 src 198.51.100.7"\n' > "$T/bin/ip"
chmod +x "$T/bin/helm" "$T/bin/ip"
cidrs() { sh "$HERE/blocked-cidrs.sh"; }
usual='"10.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16", "198.51.100.0/24"'
check "bloqueia as faixas usuais e a rede da VM" "$(cidrs)" "[$usual]"
check "BLOCKED_CIDRS soma redes" "$(BLOCKED_CIDRS='203.0.113.0/25, 203.0.113.128/25 10.1.0.0/16' cidrs)" "[$usual, \"203.0.113.0/24\"]"
echo '{"egress":{"blockedCIDRs":["10.0.0.0/8","203.0.113.0/24"]}}' > "$T/release"
check "atualizar mantém o que já era bloqueado" "$(cidrs)" "[$usual, \"203.0.113.0/24\"]"
echo null > "$T/release"
check "instalação sem valores próprios" "$(cidrs)" "[$usual]"
fails "rede inválida é erro" "rede inválida" env BLOCKED_CIDRS=rede sh "$HERE/blocked-cidrs.sh"
echo '{}' > "$T/release"; : > "$T/get-falha"
fails "sem ler os valores atuais, não devolve lista menor" "ler os valores" sh "$HERE/blocked-cidrs.sh"
rm "$T/get-falha"
echo 'egress: { blockedCIDRs: [203.0.113.0/24] }' > "$LOCAL_VALUES"
fails "rede no arquivo local não é ignorada em silêncio" "seria ignorado" sh "$HERE/blocked-cidrs.sh"
rm "$LOCAL_VALUES"
check "o install.sh entrega a lista ao helm" \
  "$(grep -c '^helm upgrade --install remote-agents .*"\$@" --set-json "egress.blockedCIDRs=\$BLOCKED"' "$HERE/install.sh")" 1
: > "$T/helm-fora"
fails "sem ler a instalação atual, não devolve lista menor" "consultar a instalação" sh "$HERE/blocked-cidrs.sh"
rm "$T/helm-fora"; printf '#!/bin/sh\nexit 1\n' > "$T/bin/ip"
fails "sem ler as redes da VM, não devolve lista menor" "listar as redes" sh "$HERE/blocked-cidrs.sh"
