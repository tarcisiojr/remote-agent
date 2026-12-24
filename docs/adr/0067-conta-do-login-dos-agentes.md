# 0067 — Perguntar quando o login do agente muda de conta

- **Status:** Aceito
- **Data:** 2026-12-24

## Contexto

O login do agente fica num volume da pessoa, montado em todas as sandboxes dela. Uma sandbox comprometida pode trocá-lo pelo de outra conta. No Claude Code, a organização de uma conta Team ou Enterprise distribui configurações, inclusive hooks, que a próxima sandbox aplica sem perguntar. Vale para qualquer agente que divida o login.

## Decisão

- **A conta é conferida antes de cada sandbox ligar:** ao criar, retomar, trocar de sandbox e entregar uma da reserva.
- **Quem lê é a plataforma**, num container auxiliar sem rede e com o volume só para leitura. O `agentd` da sandbox poderia mentir. Só o id sai dele, nunca o token. Links, arquivos especiais, grandes ou sem permissão de leitura não são aceitos: só dá para apagá-los.
- **A regra é uma, e o adaptador só diz onde ler:** `LoginFile`, `LoginAccount`, `SameAccount` e `AccountHint`, em `adapter.Adapter`. Um agente cadastrado que divide o login, sem adaptador que o leia, aparece na tela como não conferido.
- **O arquivo é lido como o client o lê.** O Claude Code diferencia a caixa das chaves do JSON, e a biblioteca do Go não. O nome é exato, e uma chave repetida, ou que só muda na caixa, torna o login não identificado.
- **A primeira conta é aceita sem perguntar, uma vez.** Depois, mesmo que a pessoa apague o login, uma conta nova, ou um login que deixou de dizer a conta, para tudo até a pessoa responder. As confirmadas formam um conjunto: alternar entre elas não pergunta.
- **Com e sem a pessoa, a mesma organização é a mesma conta.** O client pode passar a gravar o id da pessoa, ou deixar de gravá-lo. Vale a forma mais completa: duas pessoas da mesma organização continuam perguntando.
- **Na troca por uma sandbox maior, a conferência é feita duas vezes:** antes de parar a atual, para não derrubar o trabalho à toa, e com ela parada, porque a própria sandbox escolhe a hora de pedir.
- **A resposta é da pessoa, no navegador**, sobre a conta que a tela mostrou. Se ela mudou de novo, a resposta é recusada. Um token de API não responde.
- **"Não fui eu" apaga o login**, depois de uma confirmação. A conta é conferida no mesmo container que apaga. A plataforma nunca apaga sozinha.
- **Sem ninguém por perto, a execução termina na hora**, com um aviso ao dono. Quem não é o dono lê que o login mudou, sem os ids.
- **Se a leitura falha, a sandbox não liga.** Falta de permissão não conta como falha: qualquer sandbox pode tirá-la, e a pessoa precisa conseguir apagar.
- **A regra `sandbox.confirmLogin` vem ligada.** A organização a desliga, e o time só a liga.

## Limites conhecidos

- O id não prova de quem é o token. Não achamos um meio documentado de perguntar isso ao provedor. O id de uma conta com o token de outra passa.
- Um login que não diz a pessoa passa pelo de outra pessoa da mesma organização. Não abre uma porta nova: quem escreve o arquivo já pode copiar o id, e as configurações distribuídas são as da mesma organização.
- Entre conferir e montar o volume há um intervalo, e uma sandbox ligada pode regravar o login a qualquer hora. A troca é percebida na próxima vez que uma ligar.

## Alternativas consideradas

- **Um login por sandbox:** fecha o problema, mas a pessoa entraria em cada uma, e as tarefas sem ninguém por perto não funcionariam.
- **O volume só para leitura:** o agente renova o token no mesmo arquivo, e o login venceria.
- **Conferir pelo `agentd`:** ele roda na sandbox de que se desconfia.
- **Guardar uma cópia do login e restaurar:** a plataforma passaria a ter o token de todos.
- **Só avisar:** a sandbox já teria aplicado as configurações da outra conta.

## Consequências

- Cada sandbox espera um container a mais ao ligar.
- Enquanto a pergunta espera, nenhuma sandbox da pessoa liga, nem as de outro agente: todas recebem o mesmo volume.
- As reservas de gatilhos falham e são refeitas até a resposta, como em qualquer falha ao ligar.
- Se um agente mudar o formato do arquivo e deixar de dizer a conta, haverá uma pergunta a mais, e não uma troca despercebida.
