# 0014 — Economia de recursos por política, com aviso antes de apagar

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

A sandbox parada já era suspensa, mas a que não vinha de uma tarefa concluída ficava no disco para sempre. Nada limitava quantas rodavam ao mesmo tempo, o tamanho vinha só do blueprint e a regra era uma para a organização inteira. Suspender e apagar sozinho também erra de dois jeitos caros: interromper um agente que trabalha calado e perder o que ninguém enviou.

## Decisão

- **Nada muda sem o administrador.** Apagar a suspensa esquecida, o limite de ligadas e o catálogo de tamanhos vêm desligados.
- **Apagar é avisar, esperar e só então apagar.** O aviso sai com a data, na interface e no canal da pessoa, pelo menos 7 dias antes. A data fica no banco e não se antecipa: encurtar o prazo, reiniciar a plataforma ou atrasar o relógio não apaga nada mais cedo. Retomar ou fixar cancela. Com o canal fora do ar, vale o aviso da interface, e a entrega tardia adia a exclusão para sobrarem 3 dias.
- **O trabalho não enviado segura a sandbox.** Ao suspender, a plataforma pergunta ao `agentd` se há arquivo mudado, arquivo novo, stash ou commit sem push em qualquer repositório do workspace, submódulos inclusive, e guarda a resposta. Com trabalho só nela, ou sem resposta, a esquecida não é apagada: o dono é avisado uma vez. A de uma tarefa concluída, nesses casos, ganha o aviso de 7 dias.
- **Só uma sai sem aviso:** a de tarefa concluída que respondeu ter enviado tudo, não está fixada, não tem data prometida e cuja tarefa e cujo prazo já eram esses quando ela foi suspensa. Concluir a tarefa depois, ligar ou encurtar o prazo das concluídas, ou proibir fixar, dá aviso e 7 dias ao que já existe. A exclusão confere no banco que a sandbox ainda está como foi lida.
- **O limite de ligadas é contado na transação** que cria ou retoma, com a pessoa travada no banco. A API lista as ligadas à pessoa, e a interface oferece suspender uma; o texto da recusa, que também chega a agentes, não traz títulos. A tarefa da automação espera a vez no banco, e a espera sobrevive ao reinício. A reserva de um gatilho só sobe se sobrar uma vaga além dela, e cede quando a pessoa precisa da vaga: a pronta é suspensa, e a que ainda clona é apagada.
- **O tamanho é um nome num catálogo**, resolvido ao criar e ao retomar. Sem catálogo, cada blueprint usa os recursos dele.
- **O time só aperta.** `EffectivePolicy` é a única função que junta organização e time, e diz a origem de cada valor. Campo ausente é "herda"; zero é "nunca" nos tempos e "proibido" nos limites. Um valor de time que ampliaria é ignorado.
- **Quem trabalha não é suspenso.** O `agentd` olha os processos da sessão, e não o agente: vale para qualquer um. Um comando que o agente abriu conta como trabalho mesmo sem escrever nada. O dono também pode manter a sandbox ligada até uma hora marcada, dentro do máximo do administrador; reduzir o máximo encurta o que já foi pedido.
- **As datas da sessão vêm de onde o agente manda.** O control plane trata uma data no futuro como "agora": ela não adia a suspensão.
- **Os webhooks contam as mesmas decisões** ([ADR 0015](0015-webhooks-de-saida.md)): `sandbox.expiring` traz a data de exclusão, e a tarefa sem vaga é um `task.waiting` com o motivo `limit`, uma vez por espera.
- **Toda decisão automática vai para a auditoria e para uma métrica**, com rótulos de lista fixa.

## Alternativas consideradas

- **Enviar o trabalho a um branch antes de apagar:** publicaria arquivos inacabados, talvez com segredos, sem a pessoa pedir.
- **Religar a suspensa para olhar o workspace:** gastaria o que se quer economizar e ocuparia uma vaga.
- **O time ampliar os próprios prazos:** o limite da organização deixaria de ser um limite.
- **CPU como único sinal de trabalho:** um comando que espera a rede não gasta CPU.
- **Falhar a tarefa da automação sem vaga:** a issue ficaria sem resposta por um motivo que passa sozinho.

## Consequências

- Uma sandbox com trabalho não enviado fica no disco até alguém agir. O painel de **Tempos e limites** mostra quantas são.
- Arquivos ignorados pelo git, tags locais e arquivos na home, fora do workspace, não contam como trabalho. Quem depende deles fixa a sandbox.
- Também não contam o commit que só existe em submódulo de uma segunda árvore já removida e o que um filtro do git (`filter.*.clean`) esconde de propósito. Já `skip-worktree`, `assume-unchanged`, repositório sem árvore e submódulo com arquivos e sem repositório são tratados como "pode ter".
- O que o agente abre nos primeiros 5 segundos é tomado por servidor dele, e não por comando. Um servidor MCP que demora mais para subir segura a sandbox ligada por até 2 horas.
- Um comando parado há mais de 2 horas sem usar CPU deixa de contar, para um servidor esquecido não segurar a sandbox. Fora do Linux não há sinal de processos, e vale só a tela.
- Um `agentd` antigo não responde sobre o trabalho: a sandbox dele é tratada como "pode ter".
- Um workspace com mais de 100 repositórios, ou com um que o git não lê, é tratado como "pode ter".
- Restaurar um backup esquece avisos e datas, e trata o trabalho como não conferido.
- No Docker, o texto sobre os recursos que o agente lê dentro da sandbox é o da criação, mesmo depois de retomar com outro tamanho.
