# 0018 — Trabalhar pelo quadro do git

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

O agente já era acionado por label e por comentário, e movia o cartão só quando decidia usar a ferramenta para isso. Quem acompanha o trabalho pelo quadro não via o estado da tarefa nem conseguia comandá-la por ali. GitHub Projects e quadros do GitLab são diferentes: num, a coluna é um campo do projeto; no outro, uma label da issue.

## Decisão

- **Quem move o cartão é a plataforma, não o agente.** As etapas (fila, trabalhando, esperando resposta, em revisão, concluída e falhou) saem de fatos que ela conhece: a sessão abriu, o agente perguntou, o MR foi aberto ou aceito. Funciona com qualquer agente, sem depender de ele lembrar.
- **O fluxo é do gatilho.** Ele já tem o repositório, a conta, o webhook e a lista de quem aciona. Só o dono o liga: os quadros são lidos e movidos com a conta dele.
- **Só a fila é obrigatória.** Uma etapa sem coluna não move nada, para caber em quadros que já existem.
- **A coluna é guardada pelo identificador que o servidor dá**, e não pelo nome. No GitHub, renomear não quebra; no GitLab, a label é o identificador.
- **O movimento que falta fica no banco**, com a coluna desejada, as tentativas e a próxima hora. Um reinício retoma dali. Falhar em mover nunca para a tarefa: o motivo aparece no gatilho.
- **O que a plataforma viu por último distingue o movimento dela do de uma pessoa.** Um cartão achado onde ela o deixou não é ordem, então eventos repetidos e os próprios movimentos não disparam nada.
- **Vale onde o cartão está agora.** O evento do GitLab só aponta o que conferir: a plataforma lê o cartão antes de agir, porque a entrega pode atrasar ou se repetir.
- **O GitHub é consultado a cada minuto.** O webhook de movimento só existe para projetos de organização e é configurado fora do repositório. A consulta serve a todos, inclusive projetos pessoais, sem outra configuração.
- **A pessoa ganha a disputa.** Levado para fora do fluxo, o cartão fica onde ela o pôs, e a plataforma para de movê-lo até ele voltar.
- **Mover é comandar, e obedece à mesma lista do comentário.** Obedecer a todos que movem cartões é uma opção com duas chaves: a organização a permite (`boardMovers`, desligada; o time só pode recusá-la) e o dono a liga no gatilho. Quando o servidor não tem como dizer quem moveu, vale o autor da issue: é assim que um cartão posto na fila por uma automação do projeto começa. Quando ele diz algo que não bate com o que se vê, ou falha, a plataforma não supõe nada: avisa e tenta de novo.
- **Só anda com a conta de quem ainda pode usar agentes.** Se o dono do gatilho perde o acesso, o quadro para, sem comentários na issue.
- **Ligar o quadro não dispara o que já estava na fila**, a menos que a pessoa peça, depois de ver quantos são. A coluna pode estar cheia.
- **Uma fila por pessoa:** o primeiro cartão começa, e os outros esperam uma vaga, sem disputar sandboxes entre si.

## Alternativas consideradas

- **Pedir ao agente que mova o cartão:** ele esquece, erra a coluna, e um agente que falhou não move nada.
- **Webhook de projetos do GitHub:** não cobre projetos pessoais, exige um administrador da organização e daria dois comportamentos.
- **Guardar o nome da coluna:** renomear uma quebraria o fluxo em silêncio.
- **Obedecer a qualquer um que mova cartões:** quem tem acesso ao quadro nem sempre pode usar a conta do dono.
- **Um quadro próprio na plataforma:** seria mais um lugar para atualizar, quando a equipe já tem o dela.

## Consequências

- No GitHub, um movimento leva até cerca de um minuto para valer, e cada quadro acompanhado gasta consultas do limite da conta do dono.
- O quadro é lido inteiro a cada consulta; acima de 3000 cartões, a plataforma recusa e pede para arquivar.
- Os quadros de grupo do GitLab ficam de fora: a API do projeto não os lista.
- Uma issue respondida sem MR não tem um fato que a conclua: a pessoa a encerra.
- Depois de cerca de quatro horas falhando, a plataforma desiste daquele movimento até alguém salvar o fluxo de novo.
- Quem pode criar automações no projeto do GitHub consegue acionar issues de quem comanda o agente. O guia pede para restringir a administração do projeto.
- Dois gatilhos no mesmo quadro abririam tarefas em dobro e leriam o quadro em dobro. Duplicar um gatilho não copia o quadro.
- Como usar: [guia](../operations/trabalhar-pelo-quadro.md).
