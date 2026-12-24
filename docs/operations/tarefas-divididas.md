# Tarefas divididas

Uma tarefa grande pode ser feita por vários agentes ao mesmo tempo. Cada parte tem um agente, uma sandbox e um branch. No fim, outro agente junta os branches e abre **um** MR ou PR.

Serve para partes que não dependem umas das outras e mexem em arquivos diferentes. As partes não se veem enquanto trabalham: escreva em cada uma tudo de que ela precisa.

## Dividir

**Você escreve as partes.** Em **Tarefas divididas → Dividir uma tarefa**, escolha o repositório e escreva de duas partes em diante. **O que vale para todas as partes** vai para todos os agentes, também o da etapa final: use para o objetivo e o que ninguém deve mudar.

**O agente propõe.** Numa sandbox com repositório, peça ao agente para dividir a tarefa. Ele usa a ferramenta `propose_split`, e a proposta aparece em **Tarefas divididas**. Nada começa: leia cada parte, mude o que quiser e escolha **Confirmar e começar**, ou **Recusar**. As partes partem do branch, e só veem o que já foi enviado com `git push`.

O agente não escolhe as permissões nem as suas variáveis. Elas começam em **Nenhuma**, e você as escolhe ao confirmar.

## Acompanhar

A tela da tarefa mostra cada parte, com o estado, o branch, a pergunta do agente, se houver, e o gasto estimado, se a organização [definiu um preço](orcamento.md). **Responder** abre a sessão da parte. O número em **Tarefas divididas** conta as que esperam você.

Uma parte termina quando o agente envia o branch e chama `finish_part`. Se ele terminou e não chamou, por ser um agente sem essa ferramenta, use **Dar por concluída**: a plataforma confere se tudo foi enviado. A sandbox de quem termina é desligada, e continua na sua lista.

## Quando uma parte falha

As outras continuam. A tarefa espera você decidir:

- **Refazer** cria outra sandbox e outro branch, do começo. A sandbox anterior é apagada, com o que não foi enviado.
- **Seguir sem ela** deixa a parte fora do resultado.
- **Cancelar a tarefa** desliga as sandboxes de todas, também a que ainda está subindo. Os branches enviados continuam no repositório.

Depois que a etapa final começa, só ela pode ser refeita. Uma sandbox suspensa não é uma falha: retome-a, e o agente continua a conversa.

## Um MR ou vários

De fábrica, a etapa final junta os branches das partes prontas, resolve os conflitos e abre um MR ou PR. Com **um por parte**, cada agente abre o seu e não há etapa final. Dá para trocar enquanto a etapa final não abriu o dela.

O MR passa pelas mesmas regras de todos: [branches protegidos](politicas-de-seguranca.md), [identificação do agente](autoria-no-git.md) e revisão. A plataforma não mescla nada.

## Vagas e gasto

Cada parte conta nos seus limites, nos do time e no [orçamento](orcamento.md), como qualquer sandbox.

- **As partes sempre deixam uma vaga livre**, a sua e a do time. Com o limite em uma só, elas usam essa.
- A que não tem vaga espera, diz por quê e começa sozinha.
- Se a sandbox de onde a tarefa saiu segura a última vaga e está parada há 2 minutos, sem ninguém nela, é suspensa para as partes começarem. Uma sandbox fixada não é.
- Para confirmar, é preciso caber no seu número máximo de sandboxes: uma por parte e uma da etapa final.

## O que cada parte pode

O mesmo que você, e nunca mais que a sandbox de origem. Conta de código, time, repositórios liberados, rede e limites são conferidos quando cada parte começa: se a sua permissão mudou no meio, vale a de agora. Uma parte só escreve no branch dela, não lê os das outras e não se divide de novo.

## Regras da organização e do time

Em **Configurações → Segurança**: deixar dividir, partes por tarefa (4, até 12) e partes ao mesmo tempo (2). O time só desliga ou diminui. O perfil **Restrito** desliga. Quem já começou termina; a parte que ainda ia começar falha, com o motivo, se a regra foi desligada ou diminuída no meio.

A auditoria registra quem propôs, confirmou, refez, dispensou e cancelou (`split.*`), e cada push diz de que tarefa e parte veio. No git, os commits de cada parte também dizem; o de uma junção sem conflito, [não](autoria-no-git.md).

## Depois de restaurar um backup

Nada recomeça sozinho. A tarefa que estava em andamento aparece como **Parada desde o backup**, sem as suas variáveis, até você escolher **Continuar a tarefa**. Antes, confira se as partes já não terminaram depois da cópia.

## O que falta

- Foi testado com servidor de código e agente simulados. Falta usar com agentes de verdade, que podem dividir mal ou errar a junção: comece com duas partes pequenas.
- As partes são do mesmo repositório e não esperam umas pelas outras.
- Gatilhos, agendamentos e tokens de API não dividem tarefas.
- O registro de uma tarefa fica até você o apagar: o prazo de [retenção](auditoria.md#por-quanto-tempo-guardar) não o alcança.
