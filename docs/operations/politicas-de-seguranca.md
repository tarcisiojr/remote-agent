# Políticas de segurança

O que os agentes podem fazer é decidido pela organização. Cada time pode fechar mais, nunca abrir, e ninguém muda as regras só para si.

## As regras

| Regra | Campo em `policy` | Valores | Instalação nova | Quem já usava |
|---|---|---|---|---|
| Não publicar direto no branch padrão | `git.protectDefault` | `off`, `tasks`, `all` | `all` | `off` |
| Outros branches protegidos | `git.protected` | até 50 nomes, como `release/1.0` ou `release/*` | nenhum | nenhum |
| Recusar as opções de `git push -o` | `git.pushOptions` | `off`, `tasks`, `all` | `tasks` | `tasks` |
| Criar sandboxes com Docker | `sandbox.docker` | `true`, `false` | `true` | `true` |
| Abrir no navegador as portas da sandbox | `sandbox.preview` | `true`, `false` | `true` | `true` |
| Deixar o agente usar o navegador da sandbox | `sandbox.browser` | `true`, `false` | `true` | `true` |
| Deixar o agente [publicar prints no MR](navegador.md#deixar-o-agente-publicar) sem ninguém olhar antes | `sandbox.publishPrints` | `true`, `false` | `false` | `false` |
| Deixar a pessoa abrir a sandbox dela no [editor da própria máquina](editor.md) | `sandbox.editor` | `true`, `false` | `false` | `false` |
| Duração de cada acesso pelo editor, em segundos | `sandbox.editorSeconds` | 900 (15 minutos) a 43200 (12 horas) | 28800 (8 horas) | 28800 |
| Deixar a pessoa editar o código da sandbox dela no [editor no navegador](editor-no-navegador.md) | `sandbox.webEditor` | `true`, `false` | `false` | `false` |
| Duração de cada editor no navegador, em segundos | `sandbox.webEditorSeconds` | 900 (15 minutos) a 43200 (12 horas) | 28800 (8 horas) | 28800 |
| Memória de cada editor no navegador, em MB | `sandbox.webEditorMemoryMb` | 1024 a 16384 | 2048 | 2048 |
| Entregar às sandboxes do time as [variáveis dele](variaveis.md) | `sandbox.teamVariables` | `true`, `false` | `true` | `true` |
| Deixar as tarefas de gatilhos e agendamentos receberem as [variáveis da pessoa](variaveis.md#nas-tarefas-de-issues-e-agendamentos) que o dono escolher | `sandbox.taskVariables` | `true`, `false` | `true` | `true` |
| Conferir de que [conta é o login dos agentes](login-dos-agentes.md) e perguntar se mudou | `sandbox.confirmLogin` | `true`, `false` | `true` | `true` |
| Impedir imagens com falhas de segurança | `blueprints.blockFrom` | `never`, `critical`, `high`, `medium` | `critical` | `never` |
| Contar também as falhas sem correção | `blueprints.unfixed` | `true`, `false` | `false` | `false` |
| Impedir imagens não verificadas | `blueprints.unverified` | `true`, `false` | `false` | `false` |
| Permitir o revisor de código | `review.enabled` | `true`, `false` | `true` | `true` |
| Levar o login do agente à revisão de um fork | `review.forkLogin` | `true`, `false` | `false` | `false` |
| Maior mudança revisada, em KB de diff | `review.maxDiffKB` | 1 a 2048 | 256 | 256 |
| Tempo de cada revisão, em minutos | `review.maxMinutes` | 1 a 120 | 20 | 20 |
| Comentários por revisão | `review.maxComments` | 1 a 100 | 20 | 20 |
| Permitir a correção do CI | `fix.enabled` | `true`, `false` | `true` | `true` |
| Deixar o pipeline mudar durante a correção | `fix.pipelineFiles` | `true`, `false` | `false` | `false` |
| Tentativas por MR ou PR | `fix.maxAttempts` | 1 a 5 | 5 | 5 |
| Trecho do log do CI, em KB | `fix.logKB` | 1 a 128 | 32 | 32 |
| Deixar cada pessoa [gravar as próprias sessões](gravar-sessoes.md) | `recording.enabled` | `true`, `false` | `false` | `false` |
| Prazo das gravações, em dias | `recording.keepDays` | 1 a 365 | 30 | 30 |
| Tamanho de cada gravação, em MB | `recording.sessionMB` | 1 a 100 | 20 | 20 |
| Espaço das gravações de cada pessoa, em MB | `recording.personMB` | 10 a 2000 | 200 | 200 |
| Deixar [dividir uma tarefa](tarefas-divididas.md) entre agentes | `split.enabled` | `true`, `false` | `true` | `true` |
| Partes por tarefa | `split.maxParts` | 2 a 12 | 4 | 4 |
| Partes ao mesmo tempo | `split.parallel` | 1 a 12 | 2 | 2 |
| Validade do [login no navegador](login.md), em segundos | `login.maxSeconds` | 3600 (1 hora) a 2592000 (30 dias) | 43200 (12 horas) | 43200 |
| Tempo sem uso até o login acabar, em segundos | `login.idleSeconds` | 300 (5 minutos) a 2592000; `0` não limita | 0 | 0 |
| Exigir o [segundo fator](segundo-fator.md) de quem entra com senha | `login.secondFactor` | `optional`, `admins`, `everyone` | `optional` | `optional` |

As três de `login` são só da organização: um login não é de um time. As cinco de `review` são do [revisor de código](revisor-de-codigo.md), que cada gatilho liga; as quatro de `fix` são da [correção do CI](correcao-do-ci.md), que também se liga no gatilho; as três de `split` são das [tarefas divididas](tarefas-divididas.md), que só começam com a confirmação da pessoa; as quatro de `recording` são da [gravação de sessões](gravar-sessoes.md); as três de `blueprints` valem para as imagens dos blueprints e dos agentes cadastrados: [segurança dos blueprints](seguranca-blueprints.md).

`tasks` são as sandboxes abertas por gatilho ou agendamento; `all`, todas, inclusive as que a pessoa abre.

O campo ausente herda: no time, da organização; na organização, o padrão de instalação nova da tabela. Os branches do time se somam aos da organização.

**Ao atualizar uma instalação que já tem pessoas, só a conferência da [conta do login dos agentes](login-dos-agentes.md) começa ligada.** O resto não muda. Para proteger o branch padrão ou impedir imagens com falhas, a organização precisa ligar a regra.

## Onde mudar

Em **Configurações → Segurança**, escolha a organização ou um time em **Regras de**. Cada regra mostra o valor e de quem ele é: da plataforma, da organização ou do time. Todos veem as regras da organização, e os membros, as dos times deles, sem mudá-las.

- O que fecha mais vale na hora. O que abre pede confirmação, com o risco escrito. Proibir o editor no navegador também pede: a tela diz quantos estão abertos, porque eles são encerrados.
- No topo, a organização vê o que está mais aberto do que numa instalação nova.
- Maintainers, contas do time, quem comanda pelo quadro, convites para sessões, [mudanças e anexos mostrados a quem acompanha](compartilhar-sessao.md#mostrar-mudanças-e-anexos) (`sharing.changes`, ligado, e `sharing.attachments`, desligado), [preview aberto a quem acompanha](compartilhar-sessao.md#abrir-o-preview) (`sharing.preview`, desligado, que só vale com `sandbox.preview`), [controle de uma sessão](compartilhar-sessao.md#dar-o-controle) (`sharing.drive`, desligado, `sharing.driveSeconds` e `sharing.driveIdleSeconds`, o tempo que ele espera pelo dono ausente), [trabalho passado adiante](compartilhar-sessao.md#as-regras) (`sharing.handoff`), [conversa com o agente pelo chat](conversa-pelo-chat.md#a-regra-do-conteúdo) (`sharing.chatContent`, desligada) e webhooks aparecem ali só para consulta: mudam em **Configurações → Times**.

Pela API, só o administrador muda, e tokens são recusados nessas rotas. Os campos vão em `PUT /api/v1/organization` e `PUT /api/v1/teams/{id}` ([API REST](../development/api-rest.md)). `GET /api/v1/policy?teamId=…` mostra o que vale e de onde veio cada valor.

Um grupo enviado, como `sandbox`, troca o anterior inteiro, e o campo que falta nele volta a herdar. `sandbox.editor`, `sandbox.editorSeconds`, `sandbox.webEditor`, `sandbox.webEditorSeconds` e `sandbox.webEditorMemoryMb` são a exceção: ausentes, ficam como estão, e `null` volta a herdar.

Envie também a `revision` que você leu. Se outra pessoa mudou as regras nesse meio-tempo, a resposta é 409 e nada é gravado.

## Perfis prontos e arquivo

Em **Configurações → Segurança**, com a organização em **Regras de**, quem administra troca as regras de uma vez em **Perfis e arquivo**. Nada muda antes da comparação: ela lista cada regra que muda, com as que ficam mais abertas e o risco de cada uma à frente, e diz o que acontece com o que já está ligado ou compartilhado.

| Perfil | O que traz |
|---|---|
| **Padrão** | O valor de uma instalação nova em todas as regras |
| **Restrito** | Fecha Docker, preview, navegador, prints publicados pelo agente, editor na máquina da pessoa, editor no navegador, variáveis de time, variáveis da pessoa nas tarefas, revisor, correção do CI, tarefas divididas, gravação de sessões, convites, com as mudanças, os anexos e o preview que eles mostram, controle, passar o trabalho adiante, webhooks do que é dos times, contas de time, quadro, skills, playbooks e [servidores MCP](servidores-mcp.md) pessoais, servidores MCP com o login de cada pessoa e tokens de API; limita o [login no navegador](login.md) a 8 horas, e a 30 minutos sem uso; exige o [segundo fator](segundo-fator.md) de quem entra com senha; espera só 3 minutos pelo dono ausente no controle de uma sessão; protege o branch padrão e recusa as opções de push em todas as sandboxes; impede imagens com falhas médias ou piores e as não verificadas |

O nome do perfil não garante nada: leia a comparação. O Restrito não traz valor para os branches protegidos por nome, a contagem das falhas sem correção, a label dos MRs, a recusa de [tokens pessoais](conectar-por-oauth.md#exigir-a-aplicação), que antes precisa da aplicação de cada servidor, e os outros prazos, quantidades e tamanhos, que ficam como estão. Ele só fecha: um prazo de login menor que o dele, já escolhido pela organização, também fica.

**O que o Restrito recusa na hora,** para as pessoas, os gatilhos e os agendamentos:

- **Sandboxes novas de blueprints com Docker ou navegador.** As que já têm Docker continuam com ele; o navegador para também nas abertas. A comparação diz quantas têm Docker hoje.
- **Sandboxes novas de blueprints cuja imagem em uso não passa na regra.** As que já existem, abertas ou suspensas, continuam. A comparação diz quantos blueprints em uso ficariam impedidos pela imagem deles; os agentes cadastrados e o navegador têm imagens próprias, que ela não conta. O prazo de uma semana só vale para uma falha publicada depois de a imagem ser verificada.
- **Revisões de código.** As da fila param. A que já começou pode seguir até o fim do prazo dela, mas não publica mais nada.
- **Editores ligados.** Caem na hora, e ninguém liga outro.
- **Variáveis de time.** As sessões novas abrem sem elas, e o que depende de uma, como um registro de pacotes privado, falha ali. Os valores continuam guardados e voltam se a regra for reaberta.
- **Variáveis da pessoa nas tarefas.** As de gatilhos e agendamentos seguem sem nenhuma, mesmo as já escolhidas. Um agente cuja chave é uma variável da pessoa deixa de funcionar nelas.
- **A correção do CI.** O agente não recebe mais falhas; a correção que ele já começou segue.
- **Gravações de sessões em andamento.** Param na hora. As que já existem ficam com quem gravou, até o prazo.
- **Logins antigos.** Quem entrou há mais de 8 horas, ou está há 30 minutos sem usar, entra de novo. O que roda nas sandboxes continua.
- **Contas com senha sem segundo fator.** Os logins caem, os tokens de API e a conversa pelo chat param, e a pessoa liga o dela ao entrar. Quem aplica o perfil precisa já ter o seu: sem ele, a mudança é recusada.

Antes de aplicá-lo, confira se a [base de falhas](seguranca-blueprints.md) está em dia: sem ela, as imagens ficam sem verificação, e os blueprints delas param de abrir sandboxes.

**O arquivo** é um JSON com as regras da organização, as dos tokens de API e as dos perfis e skills. Use **Exportar** para guardar as de hoje ou levá-las a outra instalação, e **Comparar um arquivo** para trazê-las:

```json
{
  "format": "remote-agents/policy",
  "version": 1,
  "scope": "organization",
  "rules": {
    "git": { "protectDefault": "all", "protected": ["release/*"] },
    "sandbox": { "docker": false }
  }
}
```

- **A regra ausente fica como está**, e a comparação a mostra. O arquivo exportado traz todas.
- **É tudo ou nada.** Uma regra desconhecida, uma versão mais nova, um valor inválido ou um texto que não é UTF-8 recusa o arquivo inteiro, dizendo onde. O limite é de 64 KB.
- **Só se aplica o que foi comparado.** Se as regras ou o arquivo mudaram depois da comparação, a tentativa não é aplicada: compare de novo.
- **Se a resposta se perder**, a tela não sabe se as regras mudaram. Compare de novo: se nada mais aparecer para mudar, elas foram aplicadas.
- **Não leva segredos, pessoas nem times**, mas leva os nomes dos branches protegidos e a label dos MRs. Confira-os antes de publicar o arquivo.

**O que o arquivo e os perfis não cobrem:** os destinos de rede, os repositórios liberados, os endereços dos webhooks, os tempos e limites e as formas de entrar, que dependem da instalação; e as regras de cada time, que continuam valendo. Elas só fecham mais, menos na [identificação do agente no git](autoria-no-git.md): se a organização deixa (`authorship.teamsChange`), cada time escolhe a dele, e pode deixar de identificar o agente ou publicar o endereço da sessão. Desligada, a escolha dos times é ignorada.

## Branches protegidos

O push é recusado antes de sair da plataforma, e o agente lê o motivo no próprio git:

```text
a organização não deixa publicar direto em main; envie para outro branch e abra o MR com open_merge_request
```

- `*` vale por qualquer trecho, com barras inclusive: `release/*` cobre `release/2026/01`. Maiúsculas não contam.
- Apagar um branch protegido também é recusado.
- Num repositório vazio, o primeiro push cria o branch padrão normalmente.
- Os branches da lista valem em todas as sandboxes, seja qual for o nível do branch padrão.
- Se a plataforma não consegue confirmar qual é o branch padrão, o push é recusado. Ela lembra a resposta por 5 minutos: depois de trocar o branch padrão no servidor, espere esse tempo.

### O que o token precisa

Para saber qual é o branch padrão, a plataforma lê o projeto pela API do servidor, com o token da conta. A permissão mínima:

| Servidor | Publicar com o branch padrão protegido | Abrir MR ou PR também |
|---|---|---|
| GitLab | `read_api` e `write_repository` | `api`, que já inclui os outros dois |
| GitHub, token clássico | `repo` | `repo` |
| GitHub, token fine-grained | **Metadata** (leitura) e **Contents** (escrita) | mais **Pull requests** (escrita) |

No GitLab, `write_repository` sozinho não acessa a API: com ele, o push num branch que já existe é recusado com "confira em Configurações se o token da conta permite a leitura do projeto". No GitHub, mudar arquivos do Actions pede também o escopo `workflow`, ou **Workflows** (escrita) no fine-grained.

## Opções de push

Com `git push -o merge_request.create`, o GitLab abre um MR sem passar pela plataforma, e outra opção o aceita sozinho quando o CI passa. Por isso, onde a regra vale, só `ci.skip` é aceito.

Com `git.pushOptions` em `off`, o agente de uma tarefa pode abrir um MR que não nasce em rascunho, sem a identificação da plataforma. Onde há branch protegido, e com a [conta do time](contas-de-time.md), as opções continuam recusadas, seja qual for o valor.

## Docker, preview, navegador e variáveis

**Docker desligado:** não se cria sandbox de um blueprint com Docker, nem se troca uma sandbox para ele, e as de reserva com Docker são apagadas. As que já existem continuam com o delas, inclusive ao retomar ou refazer o ambiente; para encerrar o uso, apague-as. A tela diz a quem administra quantas são.

A plataforma guarda se cada sandbox nasceu com Docker. Se o blueprint ganha Docker depois, a que nasceu sem ele continua sem. Quando o ambiente dela precisa ser refeito, porque o container se perdeu ou o acesso foi cortado, a plataforma recusa e diz o motivo: tire o Docker do blueprint ou libere a regra.

**Sandboxes criadas antes desta versão:** a plataforma não sabe se elas nasceram com Docker, e elas seguem o blueprint **mesmo com a regra proibindo**. Se ele tem Docker, ou ganhar depois, a sandbox pode voltar com Docker quando o ambiente for refeito. Para a regra valer também para elas, apague-as e crie outras; antes, envie ao git o que quiser guardar.

**Preview desligado:** nenhum link novo abre, e as abas abertas param em até 30 segundos, inclusive as conexões que já estavam abertas, como um WebSocket. Se a plataforma não conseguir conferir a permissão, por exemplo com o banco fora por instantes, ela tenta mais uma vez, segundos depois, antes de fechar uma conexão aberta. O agente deixa de receber a instrução de oferecer o endereço nas próximas sandboxes e, se o pedir, lê o motivo da recusa. O preview aberto a quem acompanha uma sessão cai na hora, e religar a regra não o devolve.

**Navegador desligado:** as sandboxes novas de blueprints que o ligam são recusadas, com o motivo, e o agente das abertas deixa de usá-lo na hora. Ele só existe onde a instalação e o blueprint o oferecem: [navegador da sandbox](navegador.md).

**Variáveis de time desligadas:** as sessões novas abrem sem elas, e as abertas continuam com o que leram. Ninguém guarda outra, e as que existem podem ser removidas: [variáveis de ambiente](variaveis.md).

**Variáveis da pessoa nas tarefas desligadas:** as tarefas de gatilhos e agendamentos não recebem nenhuma, nem as escolhidas ou liberadas antes, a partir da próxima sessão. As sandboxes que a pessoa abre não mudam.

Em todos os casos, ligar no time não reabre o que a organização desligou.

## Auditoria

Procure `organization.update` e `team.update`. O detalhe diz o que mudou, e o que ficou mais aberto leva `(afrouxou)`:

```text
Web: git.protectDefault de all para herdado (afrouxou); sandbox.docker de herdado para false
```

Um perfil ou arquivo aplicado fica em `organization.policy_apply`, com o nome do perfil, ou `arquivo`, e cada regra que mudou.

Os pushes, recusados ou não, estão em `git.push`.

## O que as regras não fazem

- **Não substituem a proteção de branch do servidor de código.** Ligue as duas: a de lá vale também para as pessoas e para o que não passa pela plataforma.
- **Não alcançam outra credencial.** Se alguém salva um token do servidor de código como variável e a rede deixa a sandbox chegar a ele, o push vai direto. Para impedir, tire o servidor de **Configurações → Rede**: o git que passa pela plataforma continua funcionando.
- **Não julgam o conteúdo.** Um MR do agente continua precisando da revisão de uma pessoa. Para exigir a de alguém em caminhos sensíveis, como o CI, use o `CODEOWNERS` do repositório.
- **Não separam o agente de quem está no terminal.** A regra vale para a sandbox inteira: o `git push` que a pessoa digita ali também é recusado.
- **A do time só vale para o que é do time.** Uma sandbox pessoal de um membro segue a da organização.
- **Não protegem tags.** Se uma tag publica uma versão, proteja-a no servidor de código.

## O que não se desliga

| Proteção | Por quê |
|---|---|
| O token do servidor de código não entra na sandbox | O agente poderia levá-lo para fora |
| O push só vai ao repositório da sandbox | A conta da pessoa alcança muitos outros |
| A plataforma não aceita MRs, nem oferece isso ao agente | É a revisão de uma pessoa que separa o trabalho do agente da produção |
| O revisor de código não publica, não aprova e não mescla | O que ele lê pode tentar comandá-lo |
| O texto do agente não é executado como ação rápida do GitLab | Um `/approve` escrito por ele valeria como o da pessoa |
| Com a conta do time, as opções do `git push` são recusadas | O MR sairia sem dizer quem o pediu |
| Só o dono abre o terminal, e só ele convida | Ali estão o login e os segredos dele, inclusive para quem administra |
| Ao passar o trabalho adiante, só vão o branch e o resumo, e a outra pessoa aceita antes | O disco da sandbox tem o login e os segredos do dono |
| A sandbox só sai para a rede pelo proxy | É o que contém vazamentos. A [lista de destinos](rede.md) se ajusta; o caminho, não |
| O agente não amplia a própria rede | Nem trocando de blueprint, nem pedindo: só uma pessoa pede, e só quem administra libera |
| Docker só dentro da microVM | Num container comum, ele daria acesso à máquina |
| O agente não entrega um blueprint a outras pessoas sem aprovação | Ele roda scripts com a conta de quem o usa |
| O time só fecha mais, e um token de API não muda as regras | Um script vazado abriria tudo |
| A sandbox usa exatamente a imagem que foi construída | Quem trocasse a etiqueta no registry escolheria o que roda com a conta das pessoas |
| Mudanças de segurança vão para a auditoria | Uma regra que apagasse o próprio rastro não serviria |

O porquê do desenho está no [ADR 0023](../adr/0023-politicas-de-seguranca.md), e o dos perfis e do arquivo, no [ADR 0041](../adr/0041-politica-por-arquivo.md).
