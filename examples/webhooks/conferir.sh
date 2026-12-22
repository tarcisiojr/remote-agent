#!/bin/sh
# Confere um webhook da plataforma com o openssl. Para quando algo já recebeu o
# pedido (um CGI, um job de pipeline) e guardou o corpo, sem mudar nada, num arquivo.
#
#   WEBHOOK_SECRET=whsec_... sh conferir.sh ID HORARIO ASSINATURA corpo.json
#
# Os três primeiros são os cabeçalhos webhook-id, webhook-timestamp e
# webhook-signature. Sai com 0 se o evento é novo e verdadeiro, 1 se não confere e
# 2 se ele já foi tratado.
set -eu
id=$1 timestamp=$2 signatures=$3 body=$4
seen=${SEEN_DIR:-./vistos} # os eventos já tratados: a mesma entrega pode chegar de novo

refuse() { echo "$1" >&2; exit 1; }

# O id vira nome de arquivo, e o horário entra numa conta.
case $id in '' | *[!A-Za-z0-9_-]*) refuse "id inválido" ;; esac
case $timestamp in '' | *[!0-9]* | ????????????*) refuse "horário inválido" ;; esac
age=$(($(date +%s) - timestamp))
[ "$age" -le 300 ] && [ "$age" -ge -300 ] || refuse "horário fora da janela de 5 minutos"

# A chave aparece por um instante na lista de processos da máquina: se outras
# pessoas entram nela, prefira um dos outros exemplos.
key=$(printf %s "${WEBHOOK_SECRET#whsec_}" | openssl base64 -d -A | od -An -v -tx1 | tr -d ' \n')
[ -n "$key" ] || refuse "WEBHOOK_SECRET inválido"
want=v1,$({ printf '%s.%s.' "$id" "$timestamp"; cat "$body"; } | openssl dgst -sha256 -mac HMAC -macopt "hexkey:$key" -binary | openssl base64 -A)

# Durante a troca do segredo vêm duas assinaturas: basta uma bater. O shell não
# compara em tempo constante: num programa que responde à internet, quem mede as
# respostas teria uma pista da assinatura. Nele, use um dos outros exemplos.
case " $signatures " in *" $want "*) ;; *) refuse "assinatura inválida" ;; esac

mkdir -p "$seen"
mkdir "$seen/$id" 2>/dev/null || { echo "repetido $id" >&2; exit 2; }
echo "recebido $id"
