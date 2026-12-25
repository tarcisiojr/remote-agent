# Identificação do agente no git

O agente trabalha com a conta de git de quem é dono da sandbox: é ele o autor do commit, do MR e do comentário. Para quem lê o repositório, a plataforma acrescenta o que foi feito por um agente e como.

| Caso | Quando | O que aparece |
|---|---|---|
| **A pessoa** | O que ela faz pela tela (abrir um MR, por exemplo), no [editor da máquina](editor.md) ou [no navegador](editor-no-navegador.md), ou fora da plataforma | Nada |
| **Assistido** | O agente, numa sessão que a pessoa abriu | O agente e o modo |
| **Autônomo** | O agente, numa sessão que um gatilho, um agendamento ou um evento abriu | O agente, o modo, o que o acionou e quem autorizou |

Isso vale com token pessoal ou com a [aplicação do servidor](conectar-por-oauth.md). Com um GitHub App, o GitHub pode mostrar também o ícone do App ao lado do nome da pessoa.

Com a [conta do time](contas-de-time.md), o servidor mostra o robô, e não a pessoa. Se ela usa um [GitHub App instalado](robo-por-github-app.md), ele aparece como `acme-agentes[bot]` nos PRs e comentários; o autor dos commits continua a pessoa. Por isso o MR ou PR sempre diz a pedido de quem foi, também o que ela abre pela tela, e os commits sempre levam as linhas do agente, mesmo com as opções abaixo desligadas.

Numa tarefa que age com essa conta, o texto diz também **a pedido de quem**: o usuário de quem acionou por último, com a label ou um comentário. Num agendamento ou num alerta ninguém pediu na hora, e aparece só quem autorizou.

**Quem autorizou** é o dono do gatilho ou do agendamento no momento em que a tarefa rodou. **O modo é o de quem abriu a sessão** e não muda depois: se a pessoa entra na sessão de uma tarefa e continua o trabalho, ela segue como autônoma, porque não há sinal confiável de quem digitou cada coisa. Outra pessoa a quem o dono [deu o controle](compartilhar-sessao.md#dar-o-controle) aparece pelo nome. Uma sessão aberta pelo próprio agente herda o modo da que a pediu. A sessão mostra o dela no painel que abre ao clicar no nome. Um trabalho em segundo plano (`claude --bg`) que a pessoa abre depois mostra o modo da origem da sandbox: ele já corria antes.

## O que aparece

**Commit** — linhas no fim da mensagem, no formato de [trailers](https://git-scm.com/docs/git-interpret-trailers) do git:

```text
fix: corrigir o login com senha expirada

Agent: Claude Code
Agent-Mode: autonomous
Agent-Trigger: issue
Agent-Task: tsk-4f2a
Authorized-By: Ana Lima
```

`Agent-Trigger` é `issue`, `schedule`, `event` ou, numa parte de uma [tarefa dividida](tarefas-divididas.md), `split`; nela, `Agent-Task` traz a tarefa, a parte e a tentativa. As três últimas linhas são só do modo autônomo. Com a conta do time, uma tarefa de issue tem mais uma, `Requested-By`, com o usuário de quem a acionou quando a sessão abriu. Se outra pessoa conduziu a sandbox, há uma linha `Driven-By` com o nome dela, a partir da primeira tecla e até a sandbox acabar; acima de duas, a segunda linha diz quantas faltam. Cada linha tem até 100 caracteres, para passar no commitlint com as regras comuns, e nenhuma leva e-mail, endereço da plataforma ou título de issue. Um `Co-Authored-By` que o agente escreva continua lá. Quem refaz o commit de outra sessão com `--amend` troca a marca dela pela sua.

A marca não muda o que o git faria: uma mensagem vazia, um editor fechado sem escrever ou um modelo intocado continuam cancelando o commit.

**MR, PR e comentário** — uma linha visível no fim, posta pelo servidor:

```text
Agente: Claude Code (autônomo), acionado por uma issue, autorizado por Ana Lima.
```

Com a conta do time, a mesma linha diz a pedido de quem:

```text
Agente: Claude Code (autônomo), acionado por uma issue, a pedido de bia, autorizado por Ana Lima.
```

Se outra pessoa conduziu a sandbox, a linha termina com `conduzida também por Bia`.

Numa sessão da pessoa, a linha diz `(assistido), em sessão aberta pela pessoa`, que pode ter vindo da tela ou de um token de API dela. Se a sandbox é a de uma tarefa, diz isso também.

Quem escreve essa linha é o servidor. Ele tira do texto do agente o que se conhece que a esconderia (um comentário HTML aberto, uma tag que não fecha) ou a imitaria. É um filtro, não uma garantia: letras parecidas de outro alfabeto ou uma imagem podem imitá-la. Para isso, dentro de um texto comum, uma tag HTML do agente pode aparecer escrita em vez de aplicada, com um caractere invisível depois do `<`. Blocos de código, tipos como `List<String>` e imagens não mudam. Depois dela vão o link da sessão, se ligado, e uma marca invisível que a plataforma usa para o agente não responder a si mesmo. A marca invisível vai sempre, mesmo com tudo desligado.

## Achar o que o agente fez

```bash
git log --grep='^Agent-Mode: '                         # tudo o que tem marca
git log --grep='^Agent-Mode: autonomous'               # só o que ele fez sozinho
git log --format='%h %(trailers:key=Agent,valueonly,separator=%x2C) %s'
```

Nos MRs, use a label (abaixo).

## Configurar

Em **Configurações → Times → Organização**, com uma prévia de como fica:

| Opção | Padrão | Vale para |
|---|---|---|
| Nos commits | ligada | as sessões que abrirem depois da mudança |
| Nos MRs e PRs | ligada | o que for publicado depois |
| Nos comentários | ligada | o que for publicado depois |
| Link da sessão | ligado | o que for publicado depois. Só o dono abre a sessão, mas o endereço da plataforma fica visível: desligue se os repositórios forem públicos |
| Label nos MRs e PRs | nenhuma | o que for publicado depois. No GitHub, uma label que não existe é criada se a conta puder escrever. Se o servidor recusar, o MR sai sem ela e o agente é avisado |
| Cada time pode mudar | desligada | os times. Ligada, cada um escolhe as suas nas configurações dele |

Toda mudança vai para a auditoria. O que já foi publicado não muda.

## Até onde confiar

Dentro da sandbox o agente é dono do próprio ambiente. Por isso, o que se sabe se divide em dois:

| | O que é | De onde vem |
|---|---|---|
| **Garantido** | A sandbox, o dono dela, o repositório e, se foi uma tarefa que a abriu, qual | O control plane sabe sozinho |
| **Informado pela sandbox** | De qual sessão veio o pedido e, com ela, o modo e o agente; as linhas do commit | O agente consegue mudar |

Uma sessão da pessoa e uma da tarefa podem estar na mesma sandbox, e é a sandbox quem diz qual das duas pediu. Por isso a auditoria e o rodapé dizem que a sandbox é de uma tarefa mesmo quando a sessão informada é da pessoa.

**Na auditoria**, o `git.push` traz o repositório, os branches, os commits antigo e novo inteiros e a origem:

```text
https://git.example.com/acme/api.git main 3f2a…..9c41… origem=tarefa tarefa=tsk-4f2a sessão=issue-12 modo=autonomous agente=Claude Code
```

- `conduzida_por`, quando existe, traz o e-mail de quem o dono deixou digitar nessa sandbox. O servidor sabe sozinho.
- `origem` e `tarefa` são o garantido; `sessão`, `modo` e `agente`, o informado. `sessão não informada` é o normal numa sandbox criada antes desta versão, num terminal aberto nela ou quando a plataforma salva o trabalho ao parar.
- A origem fica gravada na sandbox: apagar o gatilho ou a tarefa não a muda. Só as sandboxes cujo gatilho foi apagado antes desta versão aparecem como `origem=pessoa`.
- Um push do [editor no navegador](editor-no-navegador.md) não tem origem nem sessão do agente: traz `pelo editor no navegador editor=wed-… aberto_por=ana@example.com` e, se foi uma tarefa que abriu a sandbox, `sandbox_da_tarefa`. O garantido é de qual editor ele saiu e quem o abriu. O código do projeto também roda ali, e um hook do git deixado no repositório pode enviar sem a pessoa pedir.
- O registro é do **pedido**. O servidor de código ainda pode recusá-lo, por exemplo num branch protegido.
- Os branches que já existiam vêm primeiro. Num push com centenas deles, a lista é cortada (64 KB) e diz que foi.

O agente não evita esse registro nem o rodapé pelo caminho da plataforma, que é onde está a credencial. Uma credencial que a pessoa ponha na sandbox por conta própria fica fora disso.

**Abrir MR pelo push.** O GitLab abre um MR, e pode até aceitá-lo sozinho, com `git push -o merge_request.create`. Esse MR não passa pela plataforma e sai sem rodapé:

- numa sandbox de tarefa, ou que usa a conta do time, a única opção de push aceita é `ci.skip`, sem valor. Com qualquer outra, o push é recusado, e a mensagem diz qual foi e aponta `open_merge_request`. Isso inclui `ci.variable` e `ci.input`, que mudam um pipeline cuja configuração pode não estar no branch do agente. Também é recusado o push que a plataforma não consegue ler até o fim (assinado, ou com mais branches do que cabe em 64 KB), porque poderia ter uma opção escondida;
- numa sandbox que a pessoa abriu, ele segue, e a auditoria mostra os nomes das opções, sem os valores.

**Ficam sem marca no commit:**

- merge e revert sem conflito, rebase e cherry-pick, que o git faz sem passar por `git commit`. Os commits que já tinham a marca a mantêm;
- commits feitos por um programa que não chama o `git` do `PATH`, ou por um apelido que executa um comando (`!git …`);
- o trabalho que a plataforma salva ao parar a sandbox (`agent/wip/…`), que não é do agente;
- as sandboxes criadas com uma imagem anterior a esta versão. Suspender e retomar não troca a imagem; crie outra.

Um trabalho em segundo plano leva a marca da sessão que o começou, e não a de quem o abriu depois.

O push de todos continua na auditoria. Fora de uma tarefa, um push que não puder ser lido segue normalmente, e a auditoria diz que não deu para ler todo o pedido.
