# 0033 — Limite de ligadas por time, e o orçamento que impede o que é novo

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O [ADR 0028](0028-custo-do-recurso-reservado.md) deu a cada time uma verba que só avisa. Uma organização com nós contados, ou com verba fechada, precisa que o time pare de crescer, sem que alguém perca trabalho por isso.

## Decisão

- **São duas opções por time, e as duas vêm desligadas:** quantas sandboxes ele tem ligadas ao mesmo tempo e se o orçamento atingido impede novas. Só a administração as muda, e a mudança vai para a auditoria (`budget.team`).
- **Nada ligado é desligado, e nada é apagado.** Diminuir o limite ou atingir a verba só vale para o que vem depois.
- **Sem verba, uma pessoa ainda retoma.** O trabalho preso numa sandbox suspensa vale mais que as horas que ela gasta, e a tela conta que o time já passou. A retomada feita pela automação espera. Já o limite de ligadas vale também ao retomar, como o de cada pessoa: suspender outra abre a vaga.
- **O limite é contado na transação que liga a sandbox,** com a linha do time em `team_budgets` travada, sempre depois da pessoa. Duas criações ao mesmo tempo não passam dele, e quem não tem limite não trava nada.
- **A verba é conferida antes da transação.** Ela é uma soma que só cresce com o tempo: duas criações juntas passam dela por centavos, o que não justifica uma trava. Se a soma falhar, a plataforma deixa criar e registra no log. Uma tarefa que já esperava a verba continua na fila até a soma dar certo.
- **Reservas contam como o resto do time,** e só ocupam vaga que sobra depois de deixar uma livre. Elas cedem quando uma pessoa precisa. O **teste de blueprint** conta como reserva e espera com o time impedido, sem prazo: a falta de lugar não é uma falha da versão. A atualização automática nem começa. A **construção de imagem** não conta: não é uma sandbox e não aparece no custo.
- **Trocar de sandbox não confere a verba:** o trabalho é o mesmo, e a anterior é suspensa.
- **O que a automação faz sem lugar:**

| Origem | Sem vaga no time | Sem verba |
|---|---|---|
| Issue, comentário ou quadro | A tarefa espera na fila | A tarefa espera; a issue recebe um comentário só |
| Alerta de uma ferramenta | A tarefa espera na fila | Ignorado, com o motivo no gatilho |
| Agendamento | A tarefa espera na fila | Pulado, com o motivo no gatilho; roda se a sandbox dele já está ligada |
| Revisão de código ([0035](0035-revisor-de-codigo.md)) | Espera na fila; só começa se sobrar outra vaga, como uma reserva | Espera na fila, sem aviso no MR |

- **O comentário na issue não diz o motivo,** o time nem valores: a issue pode ser pública. A tarefa guarda o mês em que contou, e não conta de novo.
- **O `PUT` do orçamento muda só o que vem no pedido,** com a linha do time travada: duas pessoas podem mudar campos diferentes ao mesmo tempo.
- **A recusa por falta de vaga diz de quem é cada sandbox** que não é de quem pediu, e a tela confirma antes de suspendê-la.
- **Uma tarefa que espera pelo time não segura as da mesma pessoa em outros times.**
- **O membro sabe que o time atingiu a verba, mas não quanto foi gasto.** O `GET /policy` traz só o mês e a data em que volta.

## Alternativas consideradas

- **Suspender ao atingir a verba:** interrompe um agente no meio do trabalho.
- **Impedir também a retomada pela pessoa:** prende o que não foi enviado ao git até o mês seguinte.
- **Guardar os alertas na fila:** semanas de alertas velhos começariam juntos no dia 1.
- **Limite entre as regras do time** (`TeamPolicy`): elas são herdadas e o time as aperta. Este é da administração e não é herdado.
- **Exigir um time em toda sandbox:** fecharia a saída de criar uma pessoal, mas mudaria o uso de quem não tem time.

## Consequências

- Uma sandbox sem time não entra em limite nem em orçamento de time. Quem precisa conter também essas usa o limite por pessoa.
- O gasto ainda passa da verba, pelo que já estava ligado e pelo que as pessoas retomam.
