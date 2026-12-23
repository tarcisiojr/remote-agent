# 0049 — Variáveis da pessoa nas tarefas de issues e agendamentos

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

A tarefa que um gatilho ou agendamento abria recebia todas as variáveis do dono. Ninguém acompanha essa sandbox desde o começo, e o texto de uma issue, de um comentário ou de um alerta influencia o que o agente faz nela. Um token pessoal guardado para outro projeto ia junto, sem ninguém ter escolhido.

As variáveis de time já têm regra e alcance próprios ([ADR 0039](0039-variaveis-por-time-e-repositorio.md)). Faltava decidir as da pessoa.

## Decisão

- **O dono escolhe em cada gatilho e agendamento:** nenhuma, só as escolhidas pelo nome, ou todas. Um novo nasce com nenhuma, e a cópia de outro também.
- **Só o dono muda e vê os nomes.** É uma ação própria (`trigger:variables`), fora do que os maintainers editam e dos escopos dos tokens de API. Os outros veem só o modo. Um token cria apenas com nenhuma.
- **A sandbox guarda a escolha ao nascer.** Sem escolha registrada, foi a pessoa que a abriu, e ela recebe todas. A automação que não disser nada fica com nenhuma: um caminho esquecido fecha, em vez de abrir.
- **A escolha do gatilho é também um teto.** Tirar uma variável dele vale nas sessões novas das sandboxes que ele já abriu. Incluir vale só para as próximas.
- **Num agendamento, a sandbox das próximas execuções acompanha a escolha**, para abrir e para fechar, na mesma transação. Ele usa a mesma sandbox sempre: com a escolha do nascimento, a mudança não valeria nunca. As sandboxes de um repositório ou blueprint anterior só fecham.
- **Fechar desfaz as liberações que a escolha nova não deixa.** Depois disso, o dono pode liberar de novo, por um ato próprio.
- **As variáveis da pessoa não entram no ambiente do container de uma tarefa**, que é fixado na criação e pode ser lido em `/proc`. O `agentd` as busca, como já fazia com as de time.
- **A reserva com outra escolha é descartada**, e não ajustada: a preparação dela pode ter gravado um valor no disco.
- **Quando falta uma, o agente a pede pelo nome.** A resposta que ele recebe não diz se a pessoa a tem. O dono a libera só naquela sandbox, no alerta ou em **Variáveis**, e pode desfazer. A liberação acompanha a troca de blueprint.
- **A regra `sandbox.taskVariables`** nasce permitida. A organização a fecha, o time só pode fechar, e o perfil Restrito a fecha. Fechada, vence as escolhas e as liberações já feitas, que ficam guardadas.
- **As do time não mudam.** Elas seguem `sandbox.teamVariables`, e a tela diz isso onde a pessoa escolhe.
- **A migração grava "todas" no que já existia**, para nenhuma automação parar ao atualizar, e marca cada um. A tela sugere revisar até o dono escolher ou confirmar que quer todas; editar outra coisa não confirma.
- **Restaurar um backup fecha tudo:** as escolhas viram nenhuma, e as liberações somem. Uma que o dono fechou depois da cópia não volta a valer. Num pacote de antes desta decisão, a restauração cria as colunas já fechadas, e a migração respeita o que encontra: sem isso, ela daria todas, como numa atualização.
- **A auditoria** registra o modo e a quantidade na troca, que outros leem, e o nome na liberação, que só o dono vê.

## Alternativas consideradas

- **Fechar também o que já existia:** mais seguro, mas pararia sem aviso as automações que dependem de um token.
- **Só uma regra da organização, sem escolha por gatilho:** obrigaria a escolher entre todas e nenhuma para todos os repositórios.
- **Entregar só a variável que o agente pedir, sem o dono:** quem escreve a issue passaria a escolher.
- **Fixar a escolha no nascimento da sandbox, sem acompanhar o gatilho:** previsível, mas não deixaria mudar um agendamento.

## Consequências

- Um agente cuja chave vem de uma variável da pessoa não funciona num gatilho novo até ela ser escolhida. A tela avisa, com o nome, e oferece incluir só essa.
- **O que um processo já leu não se recolhe.** Fechar vale nas sessões novas. O container de uma tarefa criada antes desta versão ainda tem os valores no ambiente dele até ser recriado.
- Se a plataforma não responde em 3 segundos, a sessão abre com as da pessoa que a sandbox já tinha, como no ADR 0039. Uma recém-fechada pode aparecer nessa sessão.
- As instruções de um gatilho que recebe variáveis continuam editáveis por maintainers, onde `maintainersEdit` permite, e por tokens com o escopo de escrita. Quem escolhe "todas" confia neles.
- O revisor de código não muda: recebe só as chaves que o agente declara, e nem elas num fork.
