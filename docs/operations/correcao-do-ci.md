# Correção do CI

Uma tarefa abre um MR ou PR, e o CI dele falha. Com a correção ligada, o agente recebe a falha na mesma sessão, corrige e envia outro commit no mesmo branch, até um número de tentativas. Quando não dá, a plataforma para e chama uma pessoa. **O agente nunca mescla.** Vale para o GitLab CI e o GitHub Actions, com qualquer agente homologado.

Vem desligada em cada gatilho.

## Ligar

1. Confira [o que o token precisa](#o-que-o-token-e-o-webhook-precisam).
2. Em **Configurações → Automação**, crie um gatilho de repositório ou abra **Não corrige o CI** no que já existe.
3. Em **Corrigir o CI**, escolha de 1 a 5 tentativas por MR ou PR (o comum são 2) e salve.
4. No webhook do repositório, marque também o evento de pipelines.

Vale para os MRs e PRs que as tarefas abrirem **depois** disso.

## O que o token e o webhook precisam

O token é o da [conta de código](contas-de-time.md) do gatilho.

| Servidor | Token | Evento do webhook |
|---|---|---|
| GitLab | escopo `api`, e papel de developer ou mais no projeto | **Eventos de pipeline** (*Pipeline events*) |
| GitHub, token fine-grained | permissão **Actions**, de leitura, além das que a tarefa já usa | **Workflow runs** |
| GitHub, conta conectada pelo [GitHub App](conectar-por-oauth.md) ou do time com o [App instalado](robo-por-github-app.md) | permissão **Actions**, de leitura, no App | **Workflow runs** |
| GitHub, token clássico | escopo `repo` | **Workflow runs** |

Em **Configurações → Contas de código → Permissões**, confira se o token do GitHub lê o Actions.

**Sem a permissão**, nada quebra: a tarefa e o MR seguem como antes, o agente não recebe a falha, nenhuma tentativa é gasta, e a tarefa mostra que o servidor não deixou ler o CI. Dada a permissão, a plataforma volta a olhar em até uma hora. Se o servidor responde que não achou, a tarefa diz as duas causas: o projeto ou o MR não existe mais, ou a conta do gatilho não o alcança.

**Sem o evento no webhook**, a correção funciona, mas demora mais: a plataforma consulta o CI a cada minuto na primeira hora do commit, a cada 10 minutos no primeiro dia e de hora em hora até 14 dias. Depois disso, só um evento a faz olhar.

## Quando o agente recebe a falha

Só quando tudo isto vale, conferido na API do servidor e nunca pelo que o webhook diz:

- o MR ou PR foi aberto pela plataforma naquela tarefa, está aberto e continua no branch dela. Um fork fica de fora;
- a falha é do **último commit**. O resultado atrasado de um antigo é ignorado;
- todo o pipeline terminou. Vários jobs que falham viram um aviso só;
- a falha é do código. Cancelamento, máquina que caiu, tempo esgotado e aprovação pendente não gastam tentativa nem acordam o agente. Um job que pode falhar não conta;
- a tarefa está em andamento, e o cartão dela não saiu do fluxo do [quadro](trabalhar-pelo-quadro.md);
- há lugar no limite de sandboxes ligadas, e verba no [orçamento do time](orcamento.md);
- ninguém está usando a sessão. Se o agente não informa quando está livre, a plataforma espera a sessão ser fechada e a tela ficar um minuto parada.

Enquanto espera, a tarefa mostra o motivo, e a tentativa não é gasta. Se falta vaga ou verba, a correção aparece também em [**Na fila**](tarefas-em-espera.md). O cartão do quadro só vai para "Trabalhando" quando o agente recebe a falha.

**No meio da correção, nada se decide.** Se um commit parcial, do agente ou de outra pessoa, falha enquanto ele ainda trabalha ou espera uma resposta, a plataforma espera a rodada acabar para comparar a falha, contar as tentativas e parar.

**Se não se sabe se o aviso chegou**, ele não é repetido, e a tarefa mostra o que conferir: "não se sabe se o aviso chegou ao agente" ou "o aviso ficou escrito na linha da sessão, sem o Enter". No segundo caso, abra a sessão e envie.

## O que o agente recebe

Um aviso com o MR ou PR, o commit e a tentativa, e a ferramenta `read_ci_failure`, que traz os jobs e o fim do log de cada um. O log não é digitado no terminal.

O aviso manda corrigir a causa e proíbe pular, apagar ou afrouxar testes e verificações. **É uma instrução, não uma barreira:** só a mudança no pipeline é conferida, como está abaixo. Leia o diff antes de mesclar.

Os commits e as respostas levam a [identificação do agente](autoria-no-git.md), como no resto da tarefa.

## Quando a plataforma para

- **A mesma falha voltou** depois da correção. Números, horas e hashes não contam como diferença, nem o que o servidor de CI escreve depois do erro. Sem o log de um dos jobs, a plataforma não conclui que é a mesma, e vale o limite de tentativas.
- **As tentativas acabaram**, e o CI continua falhando.
- **A definição do pipeline mudou** entre o agente receber uma falha e o CI passar. Um CI verde porque o teste foi tirado não vale. Trazer o branch de destino para o MR não para: a definição igual à dele não é uma mudança do agente. Depois que o CI passa e o agente termina, o pipeline deixa de ser conferido, até a próxima falha. São conferidos `.gitlab-ci.yml` (ou o arquivo que o projeto escolheu) e a pasta `.gitlab/ci`, no GitLab, e `.github/workflows` e `.github/actions`, no GitHub. **Um arquivo de CI incluído de outra pasta não é conferido.**

Ela comenta no MR ou PR, com os links dos jobs, e avisa o dono da tarefa. O comentário sai uma vez; só se repete se o servidor o aceitar e a resposta se perder no caminho. **A parada é definitiva naquele MR ou PR.** Para o agente continuar, comente nele, como em qualquer tarefa.

Em **Configurações → Automação**, a tarefa mostra a tentativa atual, por que parou e os jobs que falharam. As entregas e as paradas ficam na auditoria (`task.ci` e `task.ci_stopped`).

## Limites

Em **Configurações → Segurança → Correção do CI**. O time só restringe.

| Regra | Campo em `policy` | Padrão | Máximo |
|---|---|---|---|
| Correção do CI | `fix.enabled` | permitida | — |
| Mudar o pipeline ao corrigir | `fix.pipelineFiles` | proibido | — |
| Tentativas por MR ou PR | `fix.maxAttempts` | 5 | 5 |
| Trecho do log do CI, somando os jobs | `fix.logKB` | 32 KB | 128 |

As tentativas ficam no banco: reiniciar a plataforma não as devolve. Se ela cair no meio de uma entrega, a tentativa fica gasta, a falha vai de novo se ainda houver tentativa, e o pipeline continua conferido.

## O log do CI

O log é texto de terceiros: qualquer dependência ou teste escreve nele, e pode tentar comandar o agente.

- A plataforma tira cores, sequências de terminal e caracteres invisíveis, corta o começo e troca por `***` o que parece credencial.
- O filtro conhece nomes como `password`, `DB_PASS`, `token` e `auth`, opções como `--password x`, `mysql -px` e `curl -u`, `Cookie` e `Authorization`, senhas em endereços, tokens de serviços conhecidos, também quebrados em duas linhas, e tudo isso dentro de um texto em base64.
- O agente o recebe entre marcas sorteadas a cada leitura, que o texto não tem como fechar, com o aviso de que é só informação.
- O GitHub guarda o log em outro servidor. A plataforma o busca sem a credencial e recusa um endereço da rede interna, a não ser que o próprio servidor de código esteja nela.

**O que isso não garante:** nenhum filtro acha todas as credenciais. Uma senha solta, sem um nome por perto, um base64 dentro de outro ou um arquivo comprimido passam, e o que passar chega ao agente e ao serviço de modelo dele. Não deixe o CI imprimir segredos. E um texto bem escrito ainda pode enganar o agente: ele tem na sandbox o mesmo alcance de sempre, com as [mesmas políticas](politicas-de-seguranca.md).

## O que fica de fora

- CI externo que só publica um status no commit, como um Jenkins: não há log na API.
- MRs e PRs que o agente abriu fora da ferramenta da plataforma, ou em outro branch.
- Pipelines filhos do GitLab: a falha só dentro de um deles aparece como falha sem job e não vai ao agente.

## Depois de restaurar um backup

A correção volta desligada em todos os gatilhos, e o que estava em curso para: [backup](backup.md#antes-de-ligar-a-plataforma).

O porquê do desenho está no [ADR 0040](../adr/0040-correcao-do-ci.md).
