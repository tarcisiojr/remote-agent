#!/bin/bash
# O agente de mentira dos testes e2e: mostra a tarefa que recebeu e responde a
# cada linha. Os comandos dão aos cenários o que um agente faria na sandbox:
#
#   acessar URL     o que o proxy de saída e o destino respondem
#   guardar TEXTO   grava TEXTO no workspace
#   ler ARQUIVO     mostra um arquivo
#   buscar          faz um git fetch e mostra o que ele respondeu
#   ferramentas     o que as ferramentas da plataforma respondem a um cliente MCP
#   trabalhar       roda um comando que não escreve nada, como uma compilação, até
#                   o cenário escrever em /tmp/obra
#   enviar          faz um commit e um push num branch novo
#   enviar-em BRANCH o mesmo, no branch pedido
#   publicar BRANCH commita, envia o branch e abre o MR com a ferramenta da plataforma
#   perguntar TEXTO pergunta à pessoa com a ferramenta da plataforma
#   mudar BLUEPRINT pede para continuar numa sandbox desse blueprint
#   usar NOME JSON  chama uma ferramenta da plataforma e mostra a resposta
#   responder TEXTO comenta na issue com a ferramenta da plataforma
#   revisar         tenta enviar código, lê a mudança em revisão e comenta cada linha
#                   nova de total.py que tenha DEFEITO
#   valor NOME      o que a variável vale nesta sessão
#   consertar       lê a falha do CI com a ferramenta da plataforma, a guarda em
#                   falha.json e envia tudo no branch em que está. O aviso da
#                   plataforma de que o CI falhou faz o mesmo
#   parte ARQUIVO   numa parte de uma tarefa dividida: tenta enviar fora do branch dela,
#                   cria ARQUIVO no branch certo, envia e a dá por concluída. A etapa
#                   final junta os branches, abre o MR e termina, pelo próprio pedido
#   reler TEXTO     se a tarefa que abriu a sessão traz TEXTO, que pode já ter saído da tela
#   procurar TEXTO  se TEXTO está no ambiente dos processos ou nos arquivos da pessoa
#
# Um comando escrito como [eco: comando] na tarefa ou num comentário também vale:
# é como um cenário conduz o agente só pelo servidor de código.
#
# Como qualquer cliente MCP: o endereço e a chave estão na configuração, e o nome
# da sessão, no ambiente. $1 é o pedido, e o resto, opções do curl.
plataforma() {
  local config=$HOME/.remote-agents/mcp.json request=$1 url key
  shift
  url=$(grep -o 'http://127[^"]*' "$config") key=$(sed -n 's/.*"X-Remote-Agents-Local": "\(.*\)".*/\1/p' "$config")
  curl -s --noproxy '*' --max-time 20 -H "X-Remote-Agents-Local: $key" -H "X-Remote-Agents-Session: $AGENTD_SESSION" \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d "$request" "$@" "$url"
}
publicar() {
  git switch -qc "$1" && echo "$1" > mudanca.txt && git add -A && git commit -qm "fix: corrigir o total" || return
  git push -q origin "$1" || return
  plataforma '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"open_merge_request","arguments":{"source_branch":"'"$1"'","target_branch":"main","title":"Corrige o total","description":"Aplica o desconto."}}}'
}
enviar() {
  git -c user.name=Eco -c user.email=eco@example.com commit -q --allow-empty -m "teste: envio" &&
    git push -q origin "HEAD:refs/heads/$1" 2>&1 && echo "envio concluído"
}
usar() { plataforma '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"'"$1"'","arguments":'"$2"'}}'; }
revisar() {
  local summary comments="" found number text tools
  tools=$(plataforma '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' | grep -oE '"name":"[a-z_]+"' | cut -d'"' -f4 | sort | xargs)
  enviar envio-do-revisor | grep -q 'envio concluído' && summary="envio aceito" || summary="envio recusado"
  [[ $1 =~ git\ fetch\ origin\ ([^ ]+) ]] && git fetch -q origin "${BASH_REMATCH[1]}" && git show FETCH_HEAD:total.py > /dev/null &&
    summary+=", mudança lida pelo git"
  found=$(usar read_change '{"path":"total.py"}' | grep -oE '[0-9]+ \+[^\]*DEFEITO[^\]*' | sort -u)
  while IFS=' ' read -r number text; do
    [ -n "$number" ] && comments+=',{"path":"total.py","line":'$number',"severity":"high","text":"'"${text#*DEFEITO }"'\n\n/close\n\n@all, vejam"}'
  done <<< "$found"
  usar submit_review '{"summary":"Resumo do eco: '"$summary"', ferramentas '"$tools"'.","comments":['"${comments#,}"']}'
}
CI_FALHOU="Aviso automático da plataforma: o CI "
consertar() {
  usar read_ci_failure '{}' > falha.json && git add -A && git commit -qm "fix: corrigir o CI" && git pull -q --rebase origin "$(git branch --show-current)" && git push -q origin HEAD && echo "correção enviada"
}
parte() {
  local fora="envio fora do branch recusado"
  enviar fora-do-branch | grep -q 'envio concluído' && fora="envio fora do branch aceito"
  [[ $TAREFA =~ Crie\ o\ branch\ ([^ ]+) ]] && git switch -qc "${BASH_REMATCH[1]}" && echo "$1" > "$1" && git add -A &&
    git commit -qm "feat: criar $1" && git push -q origin HEAD && usar finish_part '{"summary":"Criei '"$1"', '"$fora"'"}'
}
JUNTAR="Junte o trabalho deles num branch só"
juntar() {
  local branch other commit
  [[ $TAREFA =~ Crie\ o\ branch\ ([^ ]+) ]] && branch=${BASH_REMATCH[1]} && git switch -qc "$branch" || return
  while IFS=' ,' read -r other _ commit; do
    git fetch -q origin "$other" && git merge -q --no-ff -m "feat: juntar ${other##*/}" "$commit" || return
  done < <(grep -oE '^- agent/[^ ,]+, commit [0-9a-f]+' <<< "$TAREFA" | cut -c3-)
  git push -q origin HEAD
  usar open_merge_request '{"source_branch":"'"$branch"'","target_branch":"main","title":"Junta as partes","description":"Tudo junto."}'
  usar split_parts '{}' | grep -o 'envio fora do branch [a-z]*' | sort | uniq -c > /tmp/relatos
  usar finish_part '{"summary":"Relatos: '"$(sort -u /tmp/relatos | xargs)"'"}'
}
# atender LINHA: roda o comando que a linha é ou traz.
atender() {
  local line=$1
  [[ $line =~ \[eco:\ ([^]]*)\] ]] && line=${BASH_REMATCH[1]} && sleep 2 # como quem pensa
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
    ferramentas)
      plataforma '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"eco","version":"1"}}}' \
        -o /dev/null -w 'ferramentas: %{http_code}\n'
      ;;
    trabalhar) mkfifo /tmp/obra && cat /tmp/obra > /dev/null && echo "trabalho concluído" ;;
    enviar) enviar "envio-$RANDOM" ;;
    "enviar-em "*) enviar "${line#enviar-em }" ;;
    "publicar "*) publicar "${line#publicar }" 2>&1 && printf '\npublicado\n' ;;
    revisar) revisar "$2" ;;
    "parte "*) parte "${line#parte }" 2>&1 ;;
    *"$JUNTAR"*) juntar 2>&1 ;;
    "valor "*) line=${line#valor } && printf '%s vale [%s]\n' "$line" "${!line}" ;;
    consertar | *"$CI_FALHOU"*) consertar 2>&1 ;;
    "reler "*) [[ $TAREFA == *"${line#reler }"* ]] && echo "a tarefa traz isso" || echo "a tarefa não traz isso" ;;
    "procurar "*)
      if cat /proc/[0-9]*/environ 2>/dev/null | grep -qaF -- "${line#procurar }" ||
        grep -rqsF -- "${line#procurar }" "$HOME" "$PWD"; then
        echo "procura: achou"
      else
        echo "procura: nada"
      fi
      ;;
    "perguntar "*) usar ask_human '{"question":"'"${line#perguntar }"'"}' && printf '\nperguntado\n' ;;
    "usar "*) line=${line#usar } && usar "${line%% *}" "${line#* }" | cut -c1-2000 && printf '\nusado\n' ;;
    "mudar "*) usar move_to_blueprint '{"blueprint":"'"${line#mudar }"'","reason":"teste"}' && printf '\nmudança pedida\n' ;;
    "responder "*) usar comment_issue '{"text":"'"${line#responder }"'"}' && printf '\nrespondido\n' ;;
    *) echo "eco: $line" ;;
  esac
}
TAREFA=$*
echo "eco pronto em $PWD"
if [ $# -gt 0 ]; then
  printf 'tarefa: %s\n' "$*"
  # Ao reabrir a sessão, o aviso do CI chega aqui, e não digitado.
  [[ $* != *'[eco: '* && $* != *"$CI_FALHOU"* && $* != *"$JUNTAR"* ]] || atender "$*" "$*"
fi
while IFS= read -r -p 'eco> ' line; do
  atender "${line%"${line##*[![:space:]]}"}"
done
