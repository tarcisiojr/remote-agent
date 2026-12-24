# 0067 — Perguntar quando o login do agente muda de conta

- **Status:** Aceito
- **Data:** 2026-12-24

## Contexto

O login do agente fica num volume da pessoa, montado em todas as sandboxes dela. Uma sandbox comprometida pode trocá-lo pelo de outra conta. No Claude Code, a organização de uma conta Team ou Enterprise distribui configurações, inclusive hooks, que a próxima sandbox aplica sem perguntar. Vale para qualquer agente que divida o login.

## Decisão

- **A conta é conferida antes de cada sandbox ligar:** ao criar, retomar, trocar de sandbox e entregar uma da reserva.
- **Quem lê é a plataforma**, num container auxiliar sem rede e com o volume só para leitura. O `agentd` da sandbox poderia mentir. Só o id sai dele, nunca o token. Links, arquivos especiais e arquivos grandes não são lidos: contam como login que não diz a conta.
- **A regra é uma, e o adaptador só diz onde ler:** `LoginFile`, `LoginAccount` e `AccountHint`, em `adapter.Adapter`. Um agente cadastrado que divide o login, sem adaptador que o leia, aparece na tela como não conferido.
- **A primeira conta é aceita sem perguntar.** Depois, uma conta nova, ou um login que deixou de dizer a conta, para tudo até a pessoa responder. As confirmadas formam um conjunto: alternar entre elas não pergunta.
- **A resposta é da pessoa, no navegador**, sobre a conta que a tela mostrou. Se ela mudou de novo, a resposta é recusada. Um token de API não responde.
- **"Não fui eu" apaga o login**, depois de uma confirmação. A plataforma nunca apaga sozinha.
- **Sem ninguém por perto, a execução termina na hora**, com um aviso ao dono. Quem não é o dono lê que o login mudou, sem os ids.
- **Se a leitura falha, a sandbox não liga.**
- **A regra `sandbox.confirmLogin` vem ligada.** A organização a desliga, e o time só a liga.

## Limites conhecidos

- O id não prova de quem é o token. Não achamos um meio documentado de perguntar isso ao provedor. O id de uma conta com o token de outra passa.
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
