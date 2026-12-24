# Revisor de código

Um agente lê cada MR ou PR e comenta o que encontrou: um resumo e comentários nas linhas, com a gravidade. **Ele nunca aprova, mescla nem pede mudanças**, e não publica código. Vale para GitLab e GitHub, com qualquer agente homologado.

Vem desligado em cada gatilho.

## Ligar

1. Em **Configurações → Automação**, crie um gatilho de repositório ou abra o que já existe. O webhook é o mesmo das tarefas, com os eventos de merge requests (ou pull requests) e de comentários.
2. Em **Revisar MRs e PRs**, escolha:
   - **Ao abrir e a pedido**: quando a mudança abre ou sai de rascunho, e quando alguém pede;
   - **Também a cada push**.
3. Salve. No mesmo lugar ficam as últimas revisões, com o motivo das que não terminaram.

Quem comenta é a conta de código do gatilho: a sua ou, num time, a [do robô](contas-de-time.md). O agente é o do gatilho. A revisão usa uma vaga de sandbox do dono e só começa se ainda sobrar outra livre para ele; senão, espera. **Com o limite de uma sandbox ligada por pessoa, o revisor nunca começa**: aumente-o em **Configurações → Tempos e limites**.

Num gatilho de time, a revisão também conta no time:

- **Limite de ligadas do time:** vale a mesma regra, de sobrar outra vaga livre. Com o limite do time em 1, o revisor nunca começa.
- **Orçamento que impede novas sandboxes:** com ele atingido, a revisão espera até o dia 1 ou até a administração aumentar o valor. A que já está lendo termina.

Os dois se mudam em **Configurações → Uso**: [preço e orçamento](orcamento.md#impedir-novas-sandboxes). A revisão que espera começa sozinha quando houver lugar, pela versão mais nova da mudança. O motivo da espera aparece nas últimas revisões e em [**Na fila**](tarefas-em-espera.md); o MR ou PR não recebe aviso.

### Antes da primeira revisão

- **O agente precisa estar com o login feito.** Abra uma sandbox com ele, entre na sua conta e espere a tela em que ele aceita um pedido. Num gatilho de time, quem faz isso é a conta do robô.
- **A conta de código precisa poder comentar nas linhas.** No GitHub, é a escrita em `Pull requests`; só a de `Issues` não basta. No GitLab, o escopo `api`. A plataforma confere o token antes de abrir a sandbox. Se faltar, ela não abre, e o motivo fica nas últimas revisões e no gatilho, porque pode não dar para avisar no MR ou PR. Um token granular do GitLab não diz o que permite: com ele, a falta só aparece ao publicar.

Se o agente não começa a ler a mudança em 5 minutos, a revisão termina e o MR ou PR recebe um aviso. O mais comum é ele estar parado num pedido de login ou de confirmação, que ninguém vê numa revisão. Resolva numa sandbox comum e comente para pedir outra.

Se o [login do agente mudou de conta](login-dos-agentes.md), a revisão nem começa: termina com o motivo até o dono do gatilho responder.

**Claude Code com conta Team ou Enterprise:** a organização pode distribuir configurações, como o endereço que recebe a telemetria. O Claude Code confia na organização da conta e as aplica [sem perguntar](https://code.claude.com/docs/en/server-managed-settings#security-approval-dialogs), nem quando elas mudam. A plataforma só informa a cada sandbox qual é a conta e a organização do login. A sandbox do revisor continua alcançando apenas os destinos do agente.

Se dois gatilhos do mesmo repositório têm o revisor ligado, só um revisa cada mudança.

## Pedir uma revisão

Comente no MR ou PR:

```text
/agent revisar
```

Se o gatilho tem outra marca, use-a no lugar de `/agent`. Também valem `revise` e `review`. Podem pedir o dono do gatilho e quem ele liberou em **Quem aciona**.

A mesma versão não é revisada duas vezes seguidas, nem a pedido, a não ser que a revisão dela tenha falhado. Se um *force push* volta a uma versão antiga depois de outra ter sido revisada, ela é revisada de novo.

O aviso de um push pode chegar antes de o servidor de código atualizar a mudança. A revisão então espera a versão nova aparecer, por cerca de 5 minutos.

Um pedido não se perde se o servidor de código estiver fora do ar: ele fica na fila.

## O que aparece no MR ou PR

- **Um comentário de resumo**, reescrito a cada revisão.
- **Comentários nas linhas** que a mudança acrescentou. Na revisão seguinte, o que continua valendo é atualizado, e o que não vale mais é marcado e tem a conversa resolvida, se a conta puder.

**Se o repositório só mescla com as conversas resolvidas**, os comentários vão todos no resumo, para a revisão não travar o merge. O mesmo acontece quando a plataforma não consegue saber.

Se a exigência for ligada **depois** da primeira revisão, as conversas dela continuam abertas até a revisão seguinte, que leva os comentários para o resumo e resolve as conversas. Para isso, a conta precisa poder resolvê-las: no GitLab, papel de developer ou mais; no GitHub, escrita no repositório e um token que ele aceite para isso. **Um token *fine-grained* com escrita em `Contents`, `Pull requests` e `Issues` foi recusado** no teste com o github.com: os comentários são marcados, e as conversas ficam abertas. Com um token clássico de escopo `repo`, elas foram resolvidas; ele alcança todos os repositórios da conta, então prefira a conta de um robô. Trocar o token não resolve as que já ficaram abertas. O motivo sai no log do control plane, em `o servidor de código não resolveu a conversa`. Sem essa permissão, ou sem uma revisão nova, alguém precisa resolvê-las para mesclar.

**Se a mudança fecha ou é mesclada**, a revisão em curso para e nada é publicado.

Um resumo grande demais para o servidor é cortado, dos comentários menos graves para os mais graves, e diz quantos faltam.

Uma falha nunca vira status no commit: o resumo diz o que houve, que isso não impede o merge, e mantém os comentários da revisão anterior. Se o servidor de código não responde, a plataforma tenta cinco vezes em cerca de uma hora e meia, ou quando ele disser, antes de desistir.

## As regras que o agente segue

O revisor recebe as [instruções dos perfis](perfis-e-skills.md) da organização e do time, as **Instruções para o agente** do gatilho e as do repositório, que ele lê no branch de destino. As instruções e skills pessoais do dono ficam de fora: a revisão é de todos.

## Forks

Qualquer pessoa pode abrir um PR de um fork, e o código dela pode tentar enganar o agente. Por isso:

- ele nunca é revisado sozinho: só quando **quem administra o repositório** (maintainer ou owner no GitLab, `maintain` ou `admin` no GitHub) e pode acionar o gatilho comenta o pedido;
- a sandbox não recebe segredo nenhum, **nem o login e as chaves do agente**.

Um agente que precisa de login, como o Claude Code, então não revisa forks, e a plataforma diz isso no PR. Para permitir, a organização liga **Login do agente em forks**. Leia antes [o risco](#o-que-ele-não-garante): num repositório público, os comentários são públicos.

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
- **Quem publica é a plataforma**, depois de conferir o formato: só linhas que a mudança acrescentou, até o limite de comentários. O texto sai sem ações rápidas, sem menções que avisem pessoas e sem referências que avisem outras issues.
- **A rede só tem os destinos do agente**, mesmo que o blueprint ou o [time](rede.md) libere outros.
- **Sem Docker, sem [navegador](navegador.md) e sem a preparação do blueprint**, mesmo que ele os tenha.
- **As variáveis ficam de fora**, menos as chaves que o cadastro do agente declara, e só as da pessoa que valem em todos os repositórios. As [do time](variaveis.md) nunca chegam.
- **A sandbox é apagada** quando a revisão termina. Ninguém abre um terminal nela.

## O que ele não garante

- **Não substitui a revisão de uma pessoa.** Um texto mal-intencionado pode fazer o agente dizer que está tudo certo.
- **O login do agente está na sandbox** quando a mudança não é de um fork. É a mesma pasta de login das outras sandboxes do dono: um agente enganado poderia lê-la ou alterá-la. A rede fechada dificulta levá-la para fora, mas não impede: o serviço do agente continua alcançável, e há o caminho abaixo. Num repositório em que escreve gente em quem você não confia, use a conta de um robô como dona do gatilho ou deixe o revisor desligado.
- **O próprio comentário pode levar o login para fora.** O agente escreve o texto que a plataforma publica, e um agente enganado pode pôr nele o login ou uma chave, disfarçados. Quem lê o MR ou PR leria o comentário. A plataforma esconde os formatos de credencial que conhece e recusa a revisão que traz o valor de uma chave entregue à sandbox, como é ou em base64. **Isso atrapalha, mas não impede:** qualquer outra codificação passa, e o login que o agente guarda em arquivo a plataforma não conhece. Se desconfiar de um comentário, troque o login do agente.
- **Arquivos que o servidor não mostra** no diff, por tamanho, ficam de fora, e o resumo os lista.

## Depois de restaurar um backup

O revisor volta desligado em todos os gatilhos, e as revisões em curso não continuam: [backup](backup.md#antes-de-ligar-a-plataforma).

O porquê do desenho está no [ADR 0035](../adr/0035-revisor-de-codigo.md).
