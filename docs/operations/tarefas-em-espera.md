# Tarefas em espera

Uma tarefa autônoma sem lugar para começar não falha: ela espera na fila e começa sozinha. **Configurações → Automação → Na fila** mostra o que espera, por gatilho, há quanto tempo e por quê. Sem nada à espera, o bloco não aparece.

## Por que algo espera

| Motivo | Na API | O que resolve |
|---|---|---|
| Limite de sandboxes ligadas da pessoa | `limit` | Suspender uma |
| Limite de ligadas do time | `team_limit` | Alguém do time suspender uma |
| Orçamento do time | `team_budget` | O dia 1, ou a administração [aumentar](orcamento.md#impedir-novas-sandboxes) |
| O servidor de código não respondeu à conferência | `check` | Nada: a plataforma tenta de novo sozinha |
| Voltou de um backup | `restored` | Uma pessoa [confirmar](#depois-de-restaurar-um-backup) |

As [revisões](revisor-de-codigo.md) e as [correções do CI](correcao-do-ci.md) que esperam uma vaga ou a verba aparecem na mesma lista, só para leitura. Elas têm regras próprias para começar.

## Quem começa primeiro

1. Entre os gatilhos, a vaga vai para o que está há mais tempo sem começar nada da fila. Um com cinquenta issues não segura os outros.
2. Dentro de um gatilho, começa a tarefa mais antiga. A que ainda não pode ser tentada, como a que espera uma confirmação, dá o lugar à seguinte.
3. A tarefa sem lugar não segura as outras: a de um time sem verba, por exemplo, espera enquanto as demais seguem.

"2ª do gatilho" é o lugar entre as tarefas daquele gatilho. **Não é uma previsão:** quando cada gatilho tem a vez depende dos outros, e um trabalho novo que chega com uma vaga livre pode começar na hora.

## O que é conferido antes de começar

Quando chega a vez, a plataforma lê a issue no servidor de código. A tarefa sai da fila sem começar se, **depois do pedido**:

- a issue foi fechada;
- a label que a pediu foi tirada, ou o cartão saiu da fila do quadro;
- foi aberto um MR ou PR que fecha a issue;
- quem pediu não pode mais acionar o agente.

Se só o título ou o texto da issue mudou, a tarefa começa, e o agente recebe a versão de agora.

Um comentário feito enquanto a tarefa espera renova o pedido numa issue que já estava fechada. Fechar a issue com um comentário vale como fechar.

**Só um pedido é conferido assim.** Quando a tarefa já andava e a plataforma tem algo a dizer ao agente, como uma falha do CI, ela volta à fila só pela vaga: o MR ou PR dela, a label e o cartão não a tiram de lá. Num gatilho que aciona o agente a cada issue nova, tirar a label também não muda nada.

Uma falha do servidor de código não descarta nada: a tarefa mantém o lugar, e a plataforma tenta de novo, cada vez mais espaçado. Vale também para "não encontrado", que é o que ele responde a um token sem acesso. Se a tarefa fica muito tempo com esse motivo, confira a conta de código do gatilho.

## Tirar da fila

Use o **✕** da tarefa ou **Tirar todas**, no gatilho. Pode quem é dono do gatilho, quem mantém o time dele e a administração.

- A tarefa começa inteira ou não começa. Se ela começou naquele instante, a tela avisa e não a interrompe.
- A issue recebe uma resposta só, sem dizer quem cancelou. Um comentário nela pede o trabalho de novo.
- O cartão do quadro vai para **Falhou**; para **Em revisão**, se a tarefa já tinha um MR ou PR; ou para **Concluída**, se a issue foi fechada. Se a pessoa já o tirou da fila, ele fica onde está.
- Se o que esperava era uma falha do CI, ela não conta como tentativa, e vai para o agente quando a tarefa continuar.
- O dono do gatilho é avisado quando não foi ele quem tirou.

## Prazo

Cada gatilho diz por quantos dias uma tarefa espera, de 1 a 90, em **Espera na fila até…**, em **Configurações → Automação**. O padrão é 35, para quem ficou sem verba alcançar o mês seguinte. Um valor novo vale também para as que já esperam. No fim do prazo, a tarefa sai da fila, a issue recebe a resposta, e o dono, o aviso. Os agendamentos usam o padrão.

## Depois de restaurar um backup

A tarefa que esperava na cópia pode ter sido feita depois dela. Por isso, ela volta à fila na mesma ordem, com o prazo recomeçado, e **só começa depois que uma pessoa a confirma**, uma a uma ou em **Confirmar todas**. Confira antes a issue. Confirmar é de quem pode executar o gatilho; um comentário novo na issue, ou tirar o cartão da fila do quadro e levá-lo de volta, tem o mesmo efeito.

Se ela sair da fila sem confirmação, a issue e o cartão ficam como estão: a plataforma não sabe o que já foi contado ali. Veja o que mais muda em [backup](backup.md).

## Pela API

As rotas estão em [API REST](../development/api-rest.md), e pedem o escopo `triggers:write`. O [webhook](../development/webhooks.md) `task.waiting` conta que uma tarefa entrou na fila, e `task.canceled`, que saiu sem começar. A auditoria registra `task.cancel`, `task.confirm` e a mudança de prazo.

O porquê do desenho está no [ADR 0046](../adr/0046-tarefas-em-espera.md).
