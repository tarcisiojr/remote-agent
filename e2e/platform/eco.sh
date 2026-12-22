#!/bin/bash
# O agente de mentira dos testes e2e: mostra a tarefa que recebeu e responde a
# cada linha. Os comandos dão aos cenários o que um agente faria na sandbox:
#
#   acessar URL     o que o proxy de saída e o destino respondem
#   guardar TEXTO   grava TEXTO no workspace
#   ler ARQUIVO     mostra um arquivo
#   buscar          faz um git fetch e mostra o que ele respondeu
#   trabalhar N     passa N segundos sem escrever nada, como uma compilação
#   enviar          faz um commit e um push num branch novo
#   procurar TEXTO  se TEXTO está no ambiente dos processos ou nos arquivos da pessoa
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
    buscar) git fetch 2>&1 && echo "busca concluída" ;;
    "trabalhar "*) sleep "${line#trabalhar }" && echo "trabalho concluído" ;;
    enviar)
      git -c user.name=Eco -c user.email=eco@example.com commit -q --allow-empty -m "teste: envio" &&
        git push -q origin "HEAD:refs/heads/envio-$RANDOM" 2>&1 && echo "envio concluído"
      ;;
    "procurar "*)
      if cat /proc/[0-9]*/environ 2>/dev/null | grep -qaF -- "${line#procurar }" ||
        grep -rqsF -- "${line#procurar }" "$HOME" "$PWD"; then
        echo "procura: achou"
      else
        echo "procura: nada"
      fi
      ;;
    *) echo "eco: $line" ;;
  esac
done
