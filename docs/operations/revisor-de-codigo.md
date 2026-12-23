# Revisor de código

Um agente lê cada MR ou PR e comenta o que encontrou: um resumo e comentários nas linhas, com a gravidade. **Ele nunca aprova, mescla nem pede mudanças**, e não publica código. Vale para GitLab e GitHub, com qualquer agente homologado.

Vem desligado em cada gatilho.

## Ligar

1. Em **Configurações → Automação**, crie um gatilho de repositório ou abra o que já existe. O webhook é o mesmo das tarefas, com os eventos de merge requests (ou pull requests) e de comentários.
2. Em **Revisar MRs e PRs**, escolha:
   - **Ao abrir e a pedido**: quando a mudança abre ou sai de rascunho, e quando alguém pede;
   - **Também a cada push**.
3. Salve. No mesmo lugar ficam as últimas revisões, com o motivo das que não terminaram.

Quem comenta é a conta de código do gatilho: a sua ou, num time, a [do robô](contas-de-time.md). O agente é o do gatilho. A revisão usa uma vaga de sandbox do dono e, sem vaga livre, espera.

Se dois gatilhos do mesmo repositório têm o revisor ligado, só um revisa cada mudança.

## Pedir uma revisão

Comente no MR ou PR:

```text
/agent revisar
```

Se o gatilho tem outra marca, use-a no lugar de `/agent`. Também valem `revise` e `review`. Podem pedir o dono do gatilho e quem ele liberou em **Quem aciona**.

A mesma versão não é revisada duas vezes, nem a pedido, a não ser que a revisão dela tenha falhado.

## O que aparece no MR ou PR

- **Um comentário de resumo**, reescrito a cada revisão.
- **Comentários nas linhas** que a mudança acrescentou. Na revisão seguinte, o que continua valendo é atualizado, e o que não vale mais é marcado. No GitLab, a conversa também é resolvida.

**Se o repositório só mescla com as conversas resolvidas**, os comentários vão todos no resumo, para a revisão não travar o merge. O mesmo acontece quando a plataforma não consegue saber.

Uma falha nunca vira status no commit: o resumo diz o que houve e que isso não impede o merge.

## As regras que o agente segue

O revisor recebe as [instruções dos perfis](perfis-e-skills.md) da organização e do time, as **Instruções para o agente** do gatilho e as do repositório, que ele lê no branch de destino. As instruções e skills pessoais do dono ficam de fora: a revisão é de todos.

## Forks

Qualquer pessoa pode abrir um PR de um fork, e o código dela pode tentar enganar o agente. Por isso:

- ele nunca é revisado sozinho: só quando **quem administra o repositório** (maintainer ou owner no GitLab, `maintain` ou `admin` no GitHub) e pode acionar o gatilho comenta o pedido;
- a sandbox não recebe segredo nenhum, **nem o login e as chaves do agente**.

Um agente que precisa de login, como o Claude Code, então não revisa forks, e a plataforma diz isso no PR. Para permitir, a organização liga **Login do agente em forks**. Leia antes [o risco](#o-que-ele-não-garante).

## Limites

Em **Configurações → Segurança → Revisão de código**. O time só desliga e diminui.

| Regra | Campo em `policy` | Padrão | Máximo |
|---|---|---|---|
| Revisor de código | `review.enabled` | permitido | — |
| Login do agente em forks | `review.forkLogin` | proibido | — |
| Maior mudança revisada | `review.maxDiffKB` | 256 KB de diff | 2048 |
| Tempo de cada revisão | `review.maxMinutes` | 20 minutos | 120 |
| Comentários por revisão | `review.maxComments` | 20 | 100 |

Quando um limite de tamanho ou de tempo passa, o MR ou PR recebe um aviso com o motivo. Além deles, cada gatilho começa por hora só tantas revisões quantos eventos aceita (**Configurações → Tempos e limites**), e as demais esperam.

Desligar o revisor na organização ou no time vale também para as revisões na fila.

## O que o revisor alcança

O texto e o código de um MR são de terceiros e podem trazer ordens para o agente. A plataforma não conta com ele para resistir:

- **O push é recusado.** A sandbox só lê o repositório, e o token do servidor de código não entra nela.
- **Só duas ferramentas**: ler a mudança e entregar a revisão. Ele não comenta, não abre MR e não alcança a memória nem as outras ferramentas da plataforma.
- **Quem publica é a plataforma**, depois de conferir o formato: só linhas que a mudança acrescentou, até o limite de comentários. O texto sai sem ações rápidas e sem menções que avisem pessoas.
- **A rede só tem os destinos do agente**, mesmo que o blueprint libere outros.
- **As variáveis da pessoa ficam de fora**, menos as chaves que o cadastro do agente declara.
- **A sandbox é apagada** quando a revisão termina. Ninguém abre um terminal nela.

## O que ele não garante

- **Não substitui a revisão de uma pessoa.** Um texto mal-intencionado pode fazer o agente dizer que está tudo certo.
- **O login do agente está na sandbox** quando a mudança não é de um fork. É a mesma pasta de login das outras sandboxes do dono: um agente enganado poderia lê-la ou alterá-la. A rede fechada dificulta levá-la para fora, mas o próprio serviço do agente continua alcançável. Num repositório em que escreve gente em quem você não confia, use a conta de um robô como dona do gatilho ou deixe o revisor desligado.
- **Arquivos que o servidor não mostra** no diff, por tamanho, ficam de fora, e o resumo os lista.

## Depois de restaurar um backup

O revisor volta desligado em todos os gatilhos, e as revisões em curso não continuam: [backup](backup.md#antes-de-ligar-a-plataforma).

O porquê do desenho está no [ADR 0035](../adr/0035-revisor-de-codigo.md).
