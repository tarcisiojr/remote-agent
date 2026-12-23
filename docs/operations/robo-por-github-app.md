# Robô do time por GitHub App

Uma [conta de time](contas-de-time.md) no GitHub pode ser o **GitHub App instalado** na organização, no lugar de um usuário com token. A plataforma assina um pedido com a chave do App e recebe do GitHub um acesso de cerca de uma hora, para **um repositório** e só com as permissões daquela operação. Ninguém cria, cola nem renova token.

| | Token de um usuário de robô | GitHub App instalado |
|---|---|---|
| O que fica guardado | Um token de meses, com tudo o que ele alcança | A chave do App, no cofre. O acesso fica só na memória |
| O que cada operação alcança | Tudo o que o token alcança | Um repositório, com a permissão da operação |
| Quem renova | Uma pessoa, antes de vencer | A plataforma, sozinha |
| Ocupa um lugar pago na organização | Sim | Não |
| Quem aparece no PR | O usuário | O App, como `acme-agentes[bot]` |

As regras do time não mudam: [lista de repositórios, corte de quem sai, quem comanda](contas-de-time.md).

> **Ainda não provado com o GitHub de verdade.** Foi testado de ponta a ponta com um GitHub simulado, que confere a assinatura, limita cada acesso a um repositório e suspende a instalação. Comece por um repositório de teste.

## 1. Cadastrar a chave

É o mesmo App com que as pessoas [conectam as contas delas](conectar-por-oauth.md#github). Se ele já está cadastrado, falta só a chave.

1. No GitHub, na página do App, em **Private keys**, gere uma chave. O navegador baixa um arquivo `.pem`.
2. Quem administra a plataforma abre **Configurações → Acesso → Aplicações dos servidores de código**, edita a aplicação e cola o conteúdo do arquivo em **Chave privada**.
3. Apague o arquivo baixado.

A plataforma confere a chave com o GitHub antes de guardá-la e lê de lá o nome do App. A chave fica no cofre, não volta para a tela nem para a API e não vai para registro nenhum.

> **Esta chave vale por todas as instalações do App.** Quem a tem age em qualquer organização que o instalou. Use um App só da sua organização, privado, e troque a chave se ela puder ter vazado: gere outra, cole-a na plataforma e só então apague a antiga no GitHub. Nenhuma conta para.

As permissões são as [da tabela do App](conectar-por-oauth.md#github). Mudar as de um App que já está instalado só vale depois que quem administra a organização **aceita** a mudança no GitHub.

## 2. Instalar o App

Instale-o na organização, em **só os repositórios escolhidos**. Quem administra a organização instala em qualquer um. Quem administra só alguns repositórios pode instalar neles se a organização deixar e se o App não pedir permissão da organização, como **Projects**.

## 3. Usar no time

Quem faz é um maintainer do time ou quem administra a plataforma, com as [contas de time ligadas](contas-de-time.md#ligar).

1. Conecte **a sua conta pessoal** em **Configurações → Contas de código**, autorizando a aplicação. É com ela que a plataforma confere o que você administra.
2. Em **Configurações → Times**, abra o time e escolha **Cadastrar conta do time**, e **GitHub**.
3. Escolha onde o App está instalado e marque os repositórios.

**Só aparecem os repositórios que você administra no GitHub.** Sem isso, um maintainer poderia pôr no time um repositório que não é dele, porque o App alcança todos os da instalação. A conferência se repete a cada repositório que entra na lista, e a plataforma guarda o número dele no GitHub, que não muda com o nome. Se depois você deixar de administrá-lo, a conta continua: ela é do time.

A lista é sempre de repositórios, um a um. Um grupo ou "todos" não vale aqui, nem que a organização os permita: um repositório criado amanhã entraria sem ninguém provar nada.

## Trocar um token pelo App

Edite a conta do time e escolha **Usar o App instalado**. Ela **continua a mesma**: as sandboxes, os gatilhos e os agendamentos seguem, sem recriar nada. Os repositórios que ela já alcança vêm marcados, e a tela diz quais saem por você não administrá-los.

Como o robô passa a ser outro, a tela pede confirmação. Depois:

- **revogue o token antigo no GitHub**: aqui ele só sai do cofre;
- confira se algum fluxo de fora espera o usuário antigo: regras de branch, CODEOWNERS, listas de quem pode enviar.

O caminho de volta também existe: edite a conta e use **Usar um token no lugar do App**.

## O que muda quando o robô é um App

| Onde | O que esperar |
|---|---|
| **PRs, comentários e labels** | Saem como `acme-agentes[bot]`, com [a pedido de quem foi](autoria-no-git.md) |
| **Autor dos commits** | Continua a pessoa da sandbox, com as [linhas do agente](autoria-no-git.md). Só quem envia é o App |
| **Eventos** | O que o App escreve também gera webhooks. A plataforma os ignora, em **qualquer** time: a mesma instalação pode servir a vários, e um não aciona o outro |
| **Comandar o agente** | O App nunca comanda, nem na lista de **Quem mais pode acionar** |
| **CI** | Um push ou PR do App aciona o GitHub Actions, como o de uma pessoa. Só o token do próprio Actions não aciona |
| **Correção do CI** | Precisa da permissão **Actions**, de leitura |
| **Checks** | A plataforma lê o resultado do Actions e não publica checks. A permissão **Checks** não é usada |
| **GitHub Projects** | Só projetos de organização, com a permissão **Projects** dela, e só os **ligados ao repositório**: [ligue-o antes](#a-permissão-projects-não-se-limita-a-um-repositório). O de uma conta pessoal não funciona com App: use um [token clássico](trabalhar-pelo-quadro.md) |
| **Revisões** | O [revisor](revisor-de-codigo.md) comenta como o App. **A conferir com o GitHub de verdade:** a documentação dele não diz de que permissão um App precisa para marcar uma conversa como resolvida. Se ele recusar, a revisão segue, e as conversas ficam abertas. O App não pode aprovar o PR que ele mesmo abriu, e a plataforma nunca aprova nenhum |
| **Revisão obrigatória** | Como o PR é do App, quem pediu o trabalho pode aprová-lo no GitHub. Se a sua regra é ter uma segunda pessoa, exija duas aprovações ou CODEOWNERS |
| **Issues** | Ler, comentar, pôr labels e fechar precisam de **Issues**, de leitura e escrita |
| **`.github/workflows`** | Sem a permissão **Workflows**, só esses pushes são recusados |

### A permissão Projects não se limita a um repositório

O GitHub limita por repositório o que o acesso alcança no código, nos PRs, nas issues e no Actions. Com **Projects** é diferente: a permissão é da organização, e a documentação dele não diz que ela diminui quando o acesso é de um repositório só. Conte com que o acesso alcance **todos os projetos da organização**.

Quem limita é a plataforma: a conta do time só lista, lê e move cartões nos projetos **ligados ao repositório** da operação, e recusa os outros. Para usar um projeto, ligue-o ao repositório no GitHub, na página do projeto ou na aba **Projects** do repositório. O acesso só leva essa permissão nas operações do quadro e nunca entra na sandbox.

Se ninguém usa o quadro com a conta do time, não dê a permissão **Projects** ao App.

### Limites do GitHub

Cada **instalação** tem 5.000 pedidos por hora, mais 50 por repositório e por usuário acima de 20, até 12.500. No Enterprise Cloud são 15.000. Há também um limite para escritas seguidas, de cerca de 80 por minuto e 500 por hora.

O limite é **da instalação, e não do time**: times que usam a mesma dividem o mesmo limite. Se o GitHub pedir para esperar, a plataforma espera, como já faz com um token.

## Quando a conta para

A conta fica parada, com o motivo, em **Configurações → Times** e no **sino** de quem cuida do time. As sandboxes e os gatilhos que a usam mostram o mesmo motivo. Nada passa para a conta de uma pessoa.

| Motivo | O que fazer |
|---|---|
| A instalação foi suspensa | Quem a suspendeu precisa reativá-la no GitHub. Só quem suspendeu consegue |
| O App foi desinstalado | Instale-o de novo |
| O App mudou de nome | O robô passaria a ser outro usuário: confira e confirme |
| A aplicação foi apagada da plataforma | Quem administra a cadastra de novo, com a chave |
| A plataforma voltou de um backup | Confirme que **esta** cópia pode agir pelo App |

Em todos, depois de resolver, escolha **Confirmar a instalação** na conta. A plataforma confere de novo se você administra os repositórios.

**Se só um repositório sair da instalação**, a conta continua nos outros. O uso naquele é recusado, com o motivo, e volta sozinho quando o App for posto nele de novo.

**Se um repositório mudar de nome ou de dono, ou for apagado e criado de novo**, o uso nele é recusado, e os outros seguem. A prova era daquele repositório, e outro pode ter ficado com o endereço. Edite a conta, escolha **Trocar ou confirmar a instalação** e marque-o de novo.

**A chave recusada ou o GitHub fora do ar não param a conta.** O acesso em uso vale até vencer, e a plataforma tenta de novo. Se a chave foi trocada no GitHub, cole a nova em **Acesso**.

A plataforma descobre a mudança no primeiro uso depois dela, e não na hora: ela não recebe o webhook do App.

## Em Permissões

O botão **Permissões** da conta mostra o que a instalação permite e o que falta, e quais dos repositórios das automações, até 10, estão fora dela. Com mais de 10, a tela diz quantos ficaram sem conferir.

## Apagar

**Apagar a conta** encerra os acessos em uso. O App continua instalado no GitHub: para tirá-lo, desinstale-o lá. **Apagar a aplicação** para as contas de time e as pessoais que a usam.

## Backup

A chave do App vai no [backup](backup.md), que é cifrado. Numa cópia restaurada, as contas por App **voltam paradas** e não agem até alguém confirmar cada uma: sem isso, duas instalações da plataforma trabalhariam com o mesmo robô. O acesso em uso não vai no pacote, porque só existe na memória.

## No GitLab

O GitLab não tem um App instalado. O equivalente é o **token de acesso de projeto ou de grupo**, que já é um robô, com papel e validade próprios e sem ocupar um lugar pago. Crie-o em **Configurações → Tokens de acesso** do projeto ou do grupo, com o papel **Developer** e o escopo `api`, e cole-o ao [cadastrar a conta do time](contas-de-time.md#criar-o-robô). Ele tem validade: a plataforma não o renova. No GitLab.com, ele depende do plano.

## Na auditoria

Procure `team.connection_create`, `team.connection_update` e `team.connection_delete`, com os repositórios por extenso, e `code_app.create` e `code_app.update`, que dizem quando a chave mudou. Nenhuma traz a chave nem o acesso.

As decisões estão na [ADR 0052](../adr/0052-robo-por-github-app.md).
