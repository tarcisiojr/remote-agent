#!/bin/bash
# O agente de mentira dos testes e2e: mostra a tarefa que recebeu e responde a
# cada linha. Os comandos dão aos cenários o que um agente faria na sandbox:
#
#   acessar URL     o que o proxy de saída e o destino respondem
#   guardar TEXTO   grava TEXTO no workspace
#   ler ARQUIVO     mostra um arquivo
echo "eco pronto em $PWD"
[ $# -eq 0 ] || printf 'tarefa: %s\n' "$*"
while IFS= read -r -p 'eco> ' line; do
  line=${line%"${line##*[![:space:]]}"}
  case $line in
    "acessar "*)
      # O certificado do destino simulado não interessa: quem recusa é o proxy.
      curl -sk -o /dev/null --max-time 20 -w 'proxy %{http_connect}, destino %{http_code}\n' "${line#acessar }"
      ;;
    "guardar "*) printf '%s\n' "${line#guardar }" > guardado.txt && echo "guardado: ${line#guardar }" ;;
    "ler "*)
      # A interface digita o caminho de um anexo entre aspas simples.
      file=${line#ler } && file=${file#\'} && file=${file%\'}
      echo "conteúdo: $(cat -- "$file" 2>&1)"
      ;;
    *) echo "eco: $line" ;;
  esac
done
