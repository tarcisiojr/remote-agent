# Trabalhar pelo quadro do git

Com o quadro ligado, a equipe trabalha com o agente sem abrir a plataforma. Você põe o cartão da issue na fila, e ele começa. As perguntas, as respostas e o pedido de revisão acontecem na issue e no MR ou PR, e a plataforma move o cartão até a conclusão. Vale para os quadros de issues do GitLab e para o GitHub Projects.

## As etapas

Você liga cada etapa a uma coluna do seu quadro. Só a **Fila** é obrigatória.

| Etapa | Quando o cartão vai para lá |
|---|---|
| **Fila** | Você o põe, e o agente começa |
| **Trabalhando** | O agente começou, ou voltou a trabalhar depois de um comentário |
| **Esperando resposta** | O agente fez uma pergunta, publicada na issue |
| **Em revisão** | O agente abriu o MR ou PR, ou terminou uma rodada de ajustes nele |
| **Concluída** | O MR ou PR foi aceito, ou você concluiu |
| **Falhou** | A tarefa não pôde continuar; a issue ganha um comentário dizendo como tentar de novo |

- Uma etapa sem coluna não move o cartão: o trabalho segue igual. Sem **Falhou**, fica só o comentário.
- Duas etapas podem ter a mesma coluna. **Concluída** e **Falhou** não podem usar a da fila nem a de **Trabalhando**.
- As colunas que você não ligou são suas: a plataforma não mexe nelas.

## Ligar no GitLab

1. Em **Configurações → Contas de código**, conecte uma conta com o escopo `api`. Ela precisa do papel **Planner** ou maior no projeto; para o agente enviar código, **Developer**.
2. No projeto, abra **Planejar → Quadros de issues** e crie as listas do fluxo. Cada uma é uma label. **Open** e **Closed** já existem e também servem.
3. Em **Configurações → Automação**, crie o gatilho do repositório e copie a URL e o token para o webhook do projeto, com os eventos de issues, comentários e merge requests.
4. No gatilho, clique em **Acompanhar pelo quadro**. Escolha o quadro e a coluna de cada etapa (as de nome conhecido já vêm escolhidas) e clique em **Conferir**.
5. Sem problemas na conferência, clique em **Acompanhar este quadro**.

O GitLab avisa na hora de cada movimento.

## Ligar no GitHub

1. Em **Configurações → Contas de código**, conecte uma conta que mova cartões:
   - pelo **GitHub App**, com a permissão **Projects** da organização. Não foi testado com projetos de conta pessoal: [como cadastrar](conectar-por-oauth.md#github). Vale também para a conta do time com o [App instalado](robo-por-github-app.md), só em projetos de organização ligados ao repositório;
   - token **clássico**, com os escopos `repo` e `project`. É o único que serve para um projeto da sua conta pessoal;
   - token **fine-grained**, com as [permissões do repositório](../development/ambiente-local.md#github) e, na organização, a permissão **Projects** de leitura e escrita. Só alcança projetos de organização.
2. Em **Projects**, use um projeto com o campo **Status**: as opções dele são as colunas. Pode ser da organização ou da sua conta.
3. Em **Configurações → Automação**, crie o gatilho e o webhook do repositório, com os eventos *Issues*, *Issue comments*, *Pull requests* e *Pull request review comments*.
4. No gatilho, clique em **Acompanhar pelo quadro** e siga como no GitLab.

O GitHub só avisa dos movimentos em projetos de organização, e por outro webhook. Para funcionar igual em todos, a plataforma consulta o quadro cerca de uma vez por minuto: é quanto um movimento seu pode demorar a valer. Comentários e merges chegam na hora.

## No dia a dia

- **Começar:** ponha o cartão na fila. Ele precisa ser de uma issue do repositório do gatilho; rascunhos do GitHub Projects não servem.
- **Vários de uma vez:** o primeiro começa, e os outros esperam a vez, na ordem em que entraram, conforme o seu limite de sandboxes. Se você tirar o cartão da fila, a tarefa não começa; veja [tarefas em espera](tarefas-em-espera.md).
- **Responder ou pedir ajustes:** comente na issue ou no MR ou PR.
- **Retomar:** arraste o cartão de volta para a fila ou para **Trabalhando**. O agente relê os comentários e continua. Um comentário numa tarefa concluída também a retoma. Se a issue estava fechada, a plataforma a reabre no GitLab, onde uma issue fechada não sai de **Closed**; no GitHub, ela continua fechada.
- **Concluir à mão:** leve o cartão para a coluna de **Concluída** ou feche a issue. A tarefa termina, e a sandbox segue a [regra das concluídas](../architecture/03-fluxos.md#c-revisão).
- **Tirar do fluxo:** leve o cartão para uma coluna que não é de nenhuma etapa. A plataforma para de movê-lo até ele voltar. O agente não é interrompido.

Os cartões que já estavam na fila quando você ligou o quadro ficam como estão. A conferência diz quantos são, e você pode pedir para começá-los também.

## Quem comanda

Mover um cartão vale como uma ordem ao agente, que age com a sua conta. Por isso, só vale o movimento de quem já aciona o gatilho: você e as contas de **Quem aciona**. Num gatilho com a [conta de código do time](contas-de-time.md#gatilhos-e-agendamentos), quem lê e move os cartões é o robô, mas o movimento dele nunca é uma ordem; para usar o quadro, você também precisa de uma conta pessoal no mesmo servidor. O de outra pessoa não faz nada, e o motivo aparece no último evento do gatilho.

Para obedecer a todos que movem cartões no quadro, são precisas duas permissões:

1. o administrador liga **Quem move cartões no quadro pode comandar o agente**, em **Configurações → Times**, na organização. Nasce desligada, e um time pode recusá-la;
2. você liga **Quem move cartões também comanda o agente** no gatilho.

> No GitHub, às vezes o servidor não diz quem moveu o cartão, como quando uma automação do projeto o faz. Nesse caso, vale quem escreveu a issue: o cartão que um estranho abriu não vira uma ordem.
>
> **Restrinja quem administra o projeto do GitHub.** Quem pode criar automações nele consegue pôr na fila, sem aparecer como autor do movimento, as issues escritas por quem está em **Quem aciona**. Dê o papel de administração do projeto só a quem você deixaria comandar o agente.

Seja quem for que mova, o texto de uma issue escrita por alguém que não comanda o agente vai marcado como informação, e não como instrução.

## Se o cartão não anda

O agente continua trabalhando mesmo que o cartão não se mova. O motivo aparece no gatilho, em **Configurações → Automação**:

| Aviso | O que fazer |
|---|---|
| A coluna não existe mais | Escolha outra em **Acompanhar pelo quadro**. No GitHub, renomear uma opção do **Status** não desfaz a ligação; no GitLab, trocar a label da lista desfaz |
| A issue não está no quadro | Adicione-a ao projeto do GitHub |
| A conta não alcança o quadro | Troque o token por um com o acesso descrito acima |
| Não foi possível confirmar quem moveu | Mova o cartão de novo. Acontece no GitHub, se a coluna mudou de nome logo depois do movimento ou se a issue tem muitos eventos |
| O quadro está parado | Quem é dono do gatilho perdeu o acesso ou o papel que deixa usar agentes. Nada é lido nem movido com a conta dele até o acesso voltar |
| Falta uma conta pessoal do dono | O gatilho age com a conta do time: conecte a sua desse servidor em **Configurações → Contas de código** |
| O servidor atingiu o limite de uso ou não responde | Nada: a plataforma tenta de novo na hora que o servidor pedir ou, se ele não disser, com intervalos cada vez maiores, por cerca de quatro horas. Depois disso, salve o quadro de novo para ela voltar a tentar |

Um reinício da plataforma não perde nem repete movimentos.

## Limites

- **Quadros de grupo do GitLab** não aparecem na lista: use um do projeto. Se os dois usam as mesmas labels, o cartão anda nos dois.
- **Labels chamadas "Open" ou "Closed"**, no GitLab, se confundem com as listas de mesmo nome. Use outros nomes.
- **Quadros com mais de 3000 cartões** não são lidos: arquive os antigos.
- **Uma issue que só pede uma resposta**, sem MR, fica em **Trabalhando** até você concluí-la.
- **Uma resposta pelo terminal da plataforma** não tira o cartão de **Esperando resposta**; um comentário na issue tira.
- **Pedir uma variável** (`request_secret`) não muda a etapa.
- **O MR ou PR precisa sair do branch da tarefa**, `agent/issue-<número>`, que o agente recebe pronto. De outro branch, os comentários e o merge não chegam à tarefa, e você move o cartão. Não peça outro nome nas instruções do gatilho.
- **Um quadro por gatilho.** Não ligue dois gatilhos ao mesmo quadro para o mesmo repositório: cada um abriria a sua tarefa e, no GitHub, leria o quadro por conta própria, gastando em dobro o limite de uso da conta.
- **Um GitHub Enterprise Server antigo** pode não informar quem moveu o cartão: vale quem escreveu a issue.

As decisões e o porquê delas estão no [ADR 0018](../adr/0018-trabalhar-pelo-quadro.md).
