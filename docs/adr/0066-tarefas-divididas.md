# 0066 — Tarefa dividida entre agentes: a pessoa confirma, e uma etapa final junta tudo num MR

- **Status:** Aceito
- **Data:** 2026-12-24

## Contexto

Uma tarefa grande ocupa um agente por horas, e partes dela poderiam andar juntas. Vários agentes trazem riscos que um só não traz: multiplicar gasto e permissões sem ninguém pedir, tomar todas as vagas, passar instruções de uma sandbox a outra, e deixar trabalho perdido ou em dobro quando o control plane troca de réplica.

## Decisão

- **A pessoa sempre confirma.** Ela escreve as partes ou muda as que um agente propôs. A proposta é só texto: variáveis, permissões e conta não vêm do agente.
- **Cada parte é uma sandbox comum**, criada por `CreateSandbox`. Assim, limites, orçamento, rede, repositórios e permissões valem sem um caminho próprio, e com o que a pessoa pode naquele momento. O teto da sandbox de origem é gravado e vale em cada uma.
- **A troca entre as partes é pelo git.** Cada uma tem o seu branch, `agent/<tarefa>/<parte>-<tentativa>`, e o proxy do git só a deixa escrever nele e esconde os das outras. Os outros caminhos entre sandboxes da mesma pessoa ficam fechados às partes: a cópia do repositório, o blueprint dele e a gravação na memória.
- **Uma etapa final, com a própria sandbox, junta e abre o MR.** Ela não herda nada das partes além dos branches, e junta o commit conferido de cada um: um branch mudado depois não entra sem ninguém ver.
- **O relato de um agente é dado.** A etapa final o lê por uma ferramenta, marcado como não confiável, e ele nunca entra na primeira mensagem.
- **A rotina não tem memória.** Cada rodada parte do banco. Toda mudança é uma troca condicional de versão, e a parte e a sandbox dela são gravadas juntas: outra réplica continua do mesmo ponto, e cancelar disputa com começar sem meio-termo.
- **As partes nunca ocupam todas as vagas sozinhas**, na pessoa e no time, e começam uma por rodada, alternando entre as tarefas. A sandbox de origem parada cede a vaga que as partes esperam. Sem isso, a origem esperaria pelas partes, e elas, por ela.
- **A falha de uma parte espera a pessoa**, que refaz, segue sem ela ou cancela. As outras continuam.
- **Vem ligada**, com até 4 partes e 2 ao mesmo tempo: nada acontece sem a confirmação de quem paga a conta com os próprios limites.

## Alternativas consideradas

- **Vários agentes na mesma sandbox:** mais simples, mas um mexeria nos arquivos do outro, e a memória e o disco seriam disputados.
- **O agente principal cria as filhas quando quiser:** é o que alguns clients fazem dentro da própria sessão. Com sandboxes, uma instrução escondida num arquivo multiplicaria gasto e acesso.
- **A plataforma junta com `git merge`, sem agente:** resolve só o caso sem conflito, e não roda os testes.
- **Refazer sozinha a parte que falhou:** gastaria de novo num erro que costuma se repetir.
- **Uma fila comum com a dos gatilhos:** as regras são outras (a parte não tem issue para conferir), e o que é comum, a vaga, já está em `CreateSandbox`.

## Consequências

- Funciona com qualquer agente cadastrado. O que não usa as ferramentas da plataforma depende de a pessoa dar a parte por concluída.
- Uma tarefa de quatro partes usa cinco sandboxes do limite da pessoa.
- Num repositório público, uma parte pode ler os branches das outras fora da plataforma, sem credencial.
- Partes que dependem de outra, ou em repositórios diferentes, ficaram de fora.
- A restauração de um backup deixa as tarefas em andamento paradas, até a pessoa continuar.
