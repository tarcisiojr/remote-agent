# API REST

Como a API do control plane é organizada e como escrever uma rota nova. Vale
para tudo em `/api/v1`. As rotas de login (`/api/auth`), de webhooks
(`/api/hooks`) e a API interna do Relay têm contratos próprios, mas usam o mesmo
formato de erro.

## Regras gerais

| Assunto | Padrão |
|---|---|
| Endereços | Substantivos no plural, em inglês, com hífen: `/blueprint-proposals`. Até dois níveis de recurso |
| Campos JSON | `camelCase`. IDs são texto com prefixo do tipo (`sbx-`, `trg-`, `tsk-`) e 128 bits sorteados (`NewID`): não são sequenciais nem dá para adivinhá-los. Trate-os como opacos, porque os antigos são mais curtos. Toda rota confere quem pede ([ADR 0011](../adr/0011-times-e-autorizacao-central.md)), e o que está fora do alcance dessa pessoa responde 404 |
| Datas | RFC 3339 em UTC: `2026-12-20T14:44:06Z` |
| Parâmetros de controle | Começam com `_`, para não se confundirem com os campos: `_limit`, `_cursor`, `_sort`, `_fields`, `_expand` |
| O que a API não conhece | É recusado com 400, na query e no corpo. Um nome digitado errado nunca é ignorado |
| Autenticação | Cookie de sessão, com `X-Requested-With` em toda requisição que altera estado (proteção contra CSRF), ou um [token de API](api-tokens.md), nas rotas que o aceitam |

### Métodos e status

| Método | Uso | Resposta |
|---|---|---|
| `GET` | Ler | 200 |
| `POST` | Criar, ou executar uma ação (`/suspend`, `/run`, `/approve`) | 201 com o recurso; 202 quando continua em segundo plano |
| `PUT` | Substituir o recurso inteiro | 200 com o recurso, ou 204 |
| `PATCH` | Mudar só os campos enviados | 200 com o recurso, ou 204 |
| `DELETE` | Apagar, ou voltar ao padrão | 204; 202 quando continua em segundo plano |

Quem cria um recurso com endereço próprio recebe o cabeçalho `Location`.

### Quem pode o quê

`internal/controlplane/authz.go` decide, e a tabela completa está em
[Segurança](../architecture/04-seguranca.md#papéis-e-times). Para a API:

- Um recurso com `teamId` é do time; sem ele, é só do dono. Quem cria escolhe o
  time entre os seus: outro responde 422, exista ou não.
- `can` traz as ações que quem pediu pode fazer naquele recurso
  (`sandbox:open`, `trigger:edit`). Em `/me`, são as da organização, e
  `teams[].can`, as de cada time. Mostre só o que está ali, sem comparar papel
  nem dono.
- Ver uma sandbox não é ver o que há nela: quem não tem `sandbox:open` recebe as
  sessões sem título, prévia da tela nem aviso, e nenhuma porta.
- Na atividade e em `/audit`, `detailHidden: true` diz que o detalhe existe, mas só
  o dono e quem agiu o leem. Ação nova nasce assim até entrar em `openDetails`
  (`internal/controlplane/audit.go`). Nos vínculos, `titleHidden: true` diz o
  mesmo do título.
- Toda rota é declarada com `s.routes` (`api/routes.go`): resumo, corpo, resposta e
  os escopos de token que aceita. Sem `scopes`, só o navegador a usa. `TestRotasEEscopos`
  pede que ela apareça também numa das listas de `api/tokens_test.go`.
- A tabela gera a [especificação OpenAPI](../api/openapi.json). Mudou uma rota ou
  um tipo que ela usa, rode `make openapi`. Os testes da API falham se uma resposta
  sair diferente do que a especificação diz.
- Toda rota entra em uma das tabelas de `api/authz_test.go`, que dizem quem passa,
  receba ela um id ou não. `TestTodaRotaTemAcessoDefinido` percorre as rotas do
  servidor e falha se uma ficar de fora.

## Listas

Toda lista responde um objeto com `results` e `meta`:

```http
GET /api/v1/tasks?state=running&_limit=2
```

```json
{
  "results": [
    { "id": "tsk-9f2c", "title": "Corrigir login", "state": "running" },
    { "id": "tsk-71ab", "title": "Atualizar dependências", "state": "running" }
  ],
  "meta": {
    "page": { "limit": 2, "count": 2, "nextCursor": "eyJxIjoi..." },
    "links": {
      "self": "/api/v1/tasks?state=running&_limit=2",
      "next": "/api/v1/tasks?_cursor=eyJxIjoi...&_limit=2&state=running"
    },
    "sort": [{ "field": "createdAt", "order": "desc" }],
    "filters": [{ "field": "state", "operator": "eq", "values": ["running"] }]
  }
}
```

### Paginação

- `_limit` vai de 1 a 200; o padrão é 50.
- Para continuar, chame `meta.links.next`, ou repita a consulta com `_cursor`
  igual a `meta.page.nextCursor`. Os dois são nulos na última página.
- O cursor é opaco e vale só para os mesmos filtros e a mesma ordenação. Ele
  marca uma posição, não um número de página: itens novos não repetem nem
  escondem os que faltam ler.
- Não há total: contar custaria caro nas listas que crescem sem limite.

### Filtros

Cada filtro é um campo do recurso. Vários filtros se somam (E).

| Sintaxe | Significado | Tipos |
|---|---|---|
| `state=running` | Igual | todos |
| `state__in=running,failed` | Um destes, até 50 | texto, número, data |
| `title__like=login` | Contém, sem diferenciar maiúsculas | texto |
| `createdAt__gt=`, `__gte=`, `__lt=`, `__lte=` | Comparação; combine duas para um intervalo | número, data |

### Ordenação

`_sort=campo:asc` ou `_sort=campo:desc`, separados por vírgula quando houver mais
de um critério. Sem a direção, vale `asc`. Tarefas e auditoria são paginadas no
banco e ordenam só pela data, por padrão da mais recente para a mais antiga.

### Seleção de campos

`_fields=title,state` devolve só esses campos, sempre com o identificador.

### O que cada lista aceita

| Lista | Filtros | Ordenação |
|---|---|---|
| `/sandboxes` | `id`, `title`, `ownerId`, `teamId`, `blueprint`, `repoUrl`, `state`, `connected`, `createdAt`, `updatedAt` | `title`, `state`, `createdAt`, `updatedAt` |
| `/tasks` | `state`, `sandboxId`, `triggerId`, `project`, `title`, `createdAt` | `createdAt` |
| `/webhooks` | `name`, `scope`, `ownerId`, `teamId`, `host`, `state`, `createdAt` | `createdAt`, `name` |
| `/webhooks/{id}/deliveries` | `status`, `type`, `eventId`, `createdAt` | `createdAt` |
| `/tokens`, `/access/tokens` | `name`, `ownerId`, `ownerEmail`, `createdAt`, `expiresAt` | `name`, `createdAt`, `expiresAt` |
| `/audit` | `actorId`, `actor`, `tokenId`, `action`, `target`, `at` | `at` |
| `/blueprints` | `id`, `name`, `source`, `docker`, `private`, `teamId`, `repo`, `createdAt` | `name`, `createdAt` |
| `/blueprints/{id}/versions/{n}/findings` | `id`, `package`, `severity`, `group`, `blocking` | |
| `/image-exceptions` | `scope`, `targetId`, `kind`, `vulnId`, `createdAt`, `expiresAt` | `createdAt`, `expiresAt` |
| `/blueprint-proposals` | `sandboxId`, `blueprintId`, `createdAt` | `createdAt` |
| `/triggers` | `provider`, `ownerId`, `teamId`, `repoUrl`, `blueprint`, `createdAt` | `createdAt` |
| `/triggers/{id}/boards` | `name` | `name` |
| `/triggers/{id}/reviews` | `state`, `updatedAt` | `updatedAt` |
| `/schedules` | `name`, `ownerId`, `teamId`, `repoUrl`, `blueprint`, `paused`, `nextRunAt` | `name`, `nextRunAt` |
| `/memories` | `repo`, `teamId`, `title`, `byAgent`, `createdAt`, `updatedAt` | `title`, `createdAt`, `updatedAt` |
| `/secrets` | `name` | `name` |
| `/connections` | `name`, `provider`, `baseUrl`, `default`, `createdAt` | `name`, `createdAt` |
| `/themes` | `name`, `active`, `createdAt` | `name`, `createdAt` |
| `/access/people` | `name`, `email`, `role`, `origin`, `disabled`, `createdAt` | `name`, `email`, `createdAt` |
| `/access/providers` | `name`, `kind`, `enabled` | `name` |
| `/network/hosts` | `host`, `allowed`, `source`, `acceptsUploads`, `createdAt` | `host`, `createdAt` |
| `/network/blocks` | `host`, `count`, `lastAt` | `host`, `count`, `lastAt` |
| `/network/requests` | `host`, `blueprintId`, `teamId`, `internal`, `status`, `mine`, `createdAt`, `expiresAt` | `createdAt`, `expiresAt`, `host` |
| `/network/grants` | `host`, `blueprintId`, `teamId`, `createdAt`, `expiresAt` | `host`, `createdAt`, `expiresAt` |

## Expansão

Um recurso traz só o que é dele. `_expand` pede o que está relacionado, para
evitar outra chamada:

```http
GET /api/v1/sandboxes/sbx-42qgoy?_expand=links,activity
```

| Recurso | Expansões |
|---|---|
| `/sandboxes/{id}` | `links` (issues, MRs, documentos), `activity` (o que aconteceu, mais recente primeiro) |

## Erros

```json
{
  "error": {
    "code": "invalid_parameter",
    "message": "use um número de 1 a 200",
    "details": [{ "field": "_limit", "location": "query", "message": "use um número de 1 a 200" }],
    "requestId": "8d56be82-6f59-4504-bcc0-d7e16d74c38c"
  }
}
```

`code` é estável e serve para o programa decidir; `message` é para a pessoa ler e
pode mudar. `details` aparece quando se sabe qual campo foi recusado.

| Status | `code` | Quando |
|---|---|---|
| 400 | `invalid_parameter`, `invalid_request` | Query ou JSON que não dá para interpretar |
| 401 | `unauthenticated`, `wrong_password`, `invalid_token` | Falta login, ou o token não vale |
| 403 | `forbidden`, `csrf`, `origin`, `password_change_required`, `insufficient_scope`, `token_not_allowed` | Sem permissão |
| 403 | `repository_not_allowed` | A lista da organização, do time ou da conta não libera o repositório; `message` diz qual delas e quem pode mudar |
| 404 | `not_found` | Não existe, ou é de outra pessoa |
| 409 | `conflict`, `invalid_state`, `not_running` | O estado atual não permite, ou mudou desde que se leu |
| 409 | `second_factor_needed` | A regra nova exigiria de você um segundo fator que você ainda não tem: ligue o seu antes |
| 403, 429 | `suggest_not_allowed`, `too_many_suggestions` | O convite é só para ver; ou há 3 sugestões suas esperando, 10 na sessão ou 20 na última hora |
| 409 | `agent_busy`, `agent_waiting`, `agent_unknown`, `draft` | A sugestão não foi digitada e continua esperando: o agente trabalha, pede uma resposta, não se sabe o que ele faz, ou o dono digitou algo na linha |
| 409 | `suggestion_changed`, `suggestion_answered`, `suggestion_expired`, `suggestion_repeated`, `session_unconfirmed` | A sugestão não é a que se leu, já foi respondida, venceu ou é igual a uma que espera; ou a sandbox não responde |
| 409 | `trial_running` | Uma versão do blueprint ainda está sendo testada; `version` diz qual. Espere o resultado ou cancele a rodada |
| 422 | `upkeep_not_supported` | O blueprint usa uma imagem pronta: não há o que atualizar |
| 409 | `running_limit` | A pessoa já tem o máximo de sandboxes ligadas; `sandboxes` traz o `id` e o `title` delas, para suspender uma |
| 409 | `team_running_limit` | O time já tem o máximo de sandboxes ligadas; `sandboxes` traz as que a pessoa pode suspender, as próprias antes e as de outra pessoa com `ownerName`, e pode vir ausente |
| 409 | `team_budget_reached` | O time atingiu o orçamento do mês e impede novas sandboxes. Retomar continua possível |
| 409 | `connection_ambiguous`, `identity_change`, `personal_account` | Falta a pessoa escolher a conta de código, ou confirmar que ela passa a ser outra ou que é a pessoal de alguém |
| 412 | `gitlab_not_connected`, `github_not_connected`, `scm_not_connected` | Falta conectar uma conta |
| 412 | `connection_gone`, `connection_token_missing` | A conta escolhida foi apagada, ou está sem token |
| 412 | `connection_without_commander` | O gatilho age com a conta do time, e ninguém pode comandar o agente |
| 413 | `too_large` | Corpo ou arquivo grande demais |
| 422 | `validation_failed`, `invalid_theme`, `provider_unreachable`, `gitlab_rejected`, `github_rejected` | O pedido foi entendido, mas um valor não serve |
| 429 | `too_many_attempts` | Tentativas demais |
| 500 | `internal` | Falha da plataforma, sem detalhes |
| 502 | `secrets_unavailable`, `agent_error` | O cofre, o servidor de código ou a sandbox não respondeu |

Toda resposta traz `X-Request-Id`. Quem chama pode enviar o próprio, em formato
UUID. O mesmo número aparece nos registros do control plane e do Relay, em tudo o
que o pedido causou: [seguir um pedido](../operations/observabilidade.md#seguir-um-pedido).

`GET /api/healthz` diz se o processo está vivo, e `GET /api/readyz`, se ele pode
atender; os dois respondem sem login. Com réplica de reserva, o `readyz` diz também o
papel de quem respondeu (`role`).

## Rotas

Endereços relativos a `/api/v1`.

| Rota | O que faz |
|---|---|
| `GET /me` | Quem está logado, com `can` e `teams` (`id`, `name`, `role`, `can`) |
| `PUT /me/password` | Troca a própria senha; `revokeTokens` apaga também os tokens de API e desfaz as contas de chat ligadas |
| `GET /me/logins` | Onde a pessoa está conectada: navegador e sistema, quando entrou, o último uso e quando vence |
| `DELETE /me/logins/{id}` | Sai de um lugar: o terminal e os previews abertos nele caem na hora |
| `DELETE /me/logins` | Sai de todos os lugares e devolve `logoutUrl`, onde sair também do SSO; com `?others=true`, este login continua, e `logoutUrl` vem vazio |
| `GET /me/login` | Quanto falta para o login vencer. Consultar não conta como uso |
| `POST /me/login/activity` | Avisa que a pessoa está usando a plataforma. É só isto que conta como uso |
| `GET /me/second-factor` | Se a pessoa tem segundo fator, desde quando, quantos códigos de recuperação restam e se a organização o exige dela |
| `POST /me/second-factor` | Começa a ligar o segundo fator de uma conta com senha, ou a trocá-lo: pede a senha e, se já houver um, um código (`password`, `code`). Devolve a chave e o endereço do QR code, só desta vez |
| `POST /me/second-factor/confirm` | Confirma com um código (`code`), em até 15 minutos. Encerra os outros logins e devolve os códigos de recuperação, só desta vez. Com `revokeTokens`, apaga também os tokens de API e desfaz as contas de chat ligadas |
| `POST /me/second-factor/recovery-codes` | Troca os códigos de recuperação, com `password` e `code` |
| `POST /me/second-factor/disable` | Desliga o segundo fator, com `password` e `code`. `409` se a organização o exige |
| `DELETE /access/people/{id}/second-factor` | Zera o segundo fator de outra pessoa e encerra os logins dela. `409` se for o próprio, ou se a pessoa não tem um |
| `DELETE /access/people/{id}/logins` | Encerra os logins de alguém no navegador. A pessoa pode entrar de novo; os tokens de API e as contas de chat dela continuam |
| `GET /openapi.json` | Esta API em OpenAPI 3.1; aceita login ou qualquer token |
| `GET /tokens` | Tokens de API da pessoa, sem o valor. `expired` diz se venceu; `expiresAt` já conta a validade máxima da organização |
| `POST /tokens` | Cria: `name`, `scopes` e `expiresInDays` (30, se faltar). O valor vem só aqui, em `secret`. 409 se a organização desligou os tokens, se o nome se repete ou no limite de 20 |
| `DELETE /tokens/{id}` | Revoga um token próprio; o administrador, o de qualquer pessoa |
| `GET /token-policy` | Regras dos tokens: `enabled`, `maxDays` e `loginDays` (de quantos em quantos dias quem entra por um provedor precisa entrar; 0 não exige) |
| `PUT /token-policy` | Altera (administrador), com os três campos; vale na hora para os que já existem |
| `GET /access/tokens` | Tokens de todos (administrador) |
| `GET /webhooks` | [Webhooks de saída](webhooks.md) da pessoa, dos times de que é maintainer e, para o administrador, de todos. O `url` só aparece para quem criou; os outros veem o `host`. `blocked` diz por que um webhook ligado não recebe nada: `policy`, `host` ou `access` |
| `POST /webhooks` | Cria: `name`, `url` (`https`), `scope` (`personal`; `team`, com `teamId`, por um maintainer; `organization`, pelo administrador), `events` e, para nascer pausado, `state: "paused"`. O segredo vem só aqui, em `secret`. 409 se a organização desligou os webhooks ou no limite de 20 por pessoa |
| `PATCH /webhooks/{id}` | Muda `name`, `url`, `events` ou `state` (`active`, `paused`); só quem criou |
| `DELETE /webhooks/{id}` | Apaga o webhook, a fila e o histórico; quem criou, o maintainer do time ou o administrador |
| `POST /webhooks/{id}/secret` | Troca o segredo e devolve o novo; o antigo também assina por mais 24 horas |
| `POST /webhooks/{id}/ping` | Pede uma entrega de teste (202) |
| `GET /webhooks/{id}/deliveries` | Entregas dos últimos 7 dias, com o corpo enviado; nunca traz o que o destino respondeu |
| `POST /webhooks/{id}/deliveries/{deliveryId}/resend` | Envia de novo uma entrega que terminou, com o mesmo `id` e o mesmo corpo (202) |
| `GET /webhook-policy` | Regras dos webhooks: `enabled` e `hosts` (destinos aceitos; vazio aceita qualquer um da internet) |
| `PUT /webhook-policy` | Altera (administrador); desligar descarta o que esperava na fila |
| `GET /sandboxes` | Lista |
| `POST /sandboxes` | Cria (202); `teamId` a põe num time, e `connectionId` escolhe a conta de código (vazio, a do repositório; ver `GET /connections/match`; um token de API não usa a de um time). `size` escolhe um dos tamanhos permitidos (vazio, o do blueprint). 409 `running_limit` se não há vaga entre as ligadas. `prompt`, só pelo navegador, guarda o pedido da primeira sessão, e `playbookId` conta o uso do [playbook](../operations/playbooks.md) de onde ele veio e guarda o agente que ele sugere. 422 se o playbook é de outro time |
| `GET /sandboxes/{id}` | Detalhe; aceita `_expand` |
| `PATCH /sandboxes/{id}` | Muda o `title` (vazio devolve a escolha ao agente) e o `connectionId`, que só o dono troca, pelo navegador. `size` é um tamanho permitido (vazio, o do blueprint) e vale ao retomar. Só o dono usa `pinned`, que impede a exclusão automática, e `keepOnSeconds`, que a mantém ligada sem uso por esse tempo (0 cancela) |
| `DELETE /sandboxes/{id}` | Apaga (202) |
| `GET /sandboxes/{id}/network` | Destinos recusados à sandbox que continuam fora do alcance dela, só para o dono (sem token). `cause` é `organization`, `blueprint`, `limit`, `address` ou `wildcard`; `next` diz o que fazer: `request`, `pending`, `include`, `ask` ou `none`. `for` diz para quem a pessoa pode pedir (`team`, `blueprint`), e `teams`, quais times dela têm o destino, se a sandbox não é de um deles |
| `GET /sandboxes/{id}/cost` | Quanto a sandbox custou até agora (`cost`, em milionésimos de `currency`), só para o dono; vazio sem um [preço](../operations/orcamento.md) definido. `keptDays` diz que só os últimos dias entraram, e `unknownResources`, que o custo real é maior: parte do tempo não tem os recursos registrados |
| `POST /sandboxes/{id}/suspend` | Suspende (202) |
| `POST /sandboxes/{id}/resume` | Retoma (202) |
| `GET /sandboxes/{id}/changes` | O que mudou no workspace da sandbox ligada: `{repo, branch, sent, base, commits, files, truncated, activity}`. `sent` é o commit do branch no servidor de código, pelo que o repositório local sabe (vazio: o servidor não tem o branch; ausente: a sandbox é de uma versão anterior); `base` é a branch padrão do remoto (vazia: só o que não foi commitado); `files` traz `status` (`added`, `modified`, `deleted`, `renamed`, `untracked`), `added` e `removed`; `activity` é o diário do agente (instruções, arquivos editados, comandos, ferramentas da plataforma, fim do turno), do Claude Code e dos launchers dele. Com `?path=`, o diff do arquivo: `{path, patch, binary, truncated}` (404 se o arquivo não mudou; 409 com a sandbox desligada) |
| `GET /sandboxes/{id}/prints` | Os prints que o agente tirou no [navegador da sandbox](../operations/navegador.md), do mais novo para o mais antigo: `{id, sandboxId, session, url, title, mediaType, width, height, createdAt, posts}`. `posts` diz em que MRs ou PRs ele foi publicado: `{ref, url, byAgent, createdAt}`. Só o dono os vê, também com a sandbox suspensa. `url` vem sem a consulta; ela e `title` vêm da página. Somem no prazo de `printKeep`, ou com a sandbox |
| `GET /sandboxes/{id}/prints/{print}` | A imagem, em PNG ou JPEG |
| `GET /sandboxes/{id}/prints/{print}/thumbnail` | A miniatura, para listas. Tem o mesmo dono e o mesmo prazo do print; os tirados antes de ela existir vêm inteiros |
| `GET /sandboxes/{id}/print-targets` | Onde um print pode ser publicado e quem o veria: `{change, server, project, audience, account, teamAccount, targets}`. `targets` traz os MRs abertos da sandbox (`number`, `ref`, `title`, `url`, `branch`). `audience` é `project` (quem acessa o repositório), `internal` (quem tem conta no servidor), `link` (quem tem o endereço) ou `public` (qualquer pessoa). Quando não dá para publicar, `unavailable` diz por quê, como no GitHub |
| `POST /sandboxes/{id}/prints/{print}/publish` | Publica o print num comentário do MR, com `{number, alt, audience}`. `audience` repete o que `print-targets` disse: se mudou, nada sai (409). Cada print sai uma vez por MR (409). Apagar o print depois não o tira do servidor de código |
| `DELETE /sandboxes/{id}/prints/{print}` | Apaga um print antes do prazo |
| `POST /sandboxes/{id}/blueprints` | Salva o workspace como blueprint; com `teamId`, só o time o vê. Se o workspace veio de um time (`originTeam` da sandbox; `*` se de mais de um), a cópia fica nele ou, se a pessoa não é dele, só com ela (`private`); outro `teamId` responde 422. Se o conteúdo foi lido com a conta de código de um time (`accountTeam`), quem não é dele também recebe 422 |
| `POST /sandboxes/{id}/sessions` | Abre uma sessão; `agent` escolhe um agente homologado (vazio: o do blueprint ou o padrão). `withBrief: true`, só pelo navegador, começa com o resumo de quem passou o trabalho; o texto vem do servidor (422 se a sandbox não nasceu de um trabalho recebido). `prompt`, com `playbookId` se veio de um playbook, começa com esse texto, e `withPrompt: true`, com o guardado ao criar a sandbox (409 se outra sessão já o levou; se a sessão não abre, ele volta); os dois também só pelo navegador, e só um dos três por sessão |
| `DELETE /sandboxes/{id}/sessions/{name}` | Encerra a sessão |
| `GET /sandboxes/{id}/sessions/{name}/terminal` | Terminal (WebSocket) |
| `GET /sandboxes/{id}/sessions/{name}/shares` | Com quem a sessão está compartilhada, só para o dono: `{policy, shares, suggestions, attachmentsOutdated}`. `attachmentsOutdated` diz que a sandbox é antiga e não mostra anexos. `policy` traz o que a organização e o time deixam (`watch`, `suggest`, `changes`, `attachments`, `outsideTeam`, `drive`, `driveSeconds`, `driveIdleSeconds`, `maxSeconds`), com a origem; cada convite, o `level`, `changes` e `attachments` se a pessoa os vê, `byName` se foi convidada pelo nome, `watching` se a pessoa está vendo agora e `control` (`expiresAt`, `connected`, `idleIn`) se ela está no controle, em que `idleIn` diz em quantos segundos ele acaba se o dono não usar a plataforma; `suggestions`, as que esperam resposta |
| `POST /sandboxes/{id}/sessions/{name}/shares` | Convida para acompanhar, com `email` ou `teamId` e o prazo em `seconds`. `level` é `watch` (só ver, o padrão) ou `suggest` (também sugerir; 403 `suggest_not_allowed` se a regra não deixa). Convidar de novo troca o prazo e o nível; com `email` e sem `seconds`, só o nível, de quem já tem um convite em vigor (senão, 422). E-mail desconhecido e pessoa que a política não deixa recebem a mesma resposta (422) |
| `DELETE /sandboxes/{id}/sessions/{name}/shares` | Para de compartilhar a sessão com todos e derruba quem está vendo |
| `DELETE /sandboxes/{id}/shares/{shareId}` | Encerra um convite e derruba quem estava vendo por ele |
| `PUT /sandboxes/{id}/sessions/{name}/shares/access` | O dono escolhe o que um convite mostra além da tela: `{shareId ou teamId, changes, attachments, previewPort}`. `previewPort` é a porta que a pessoa passa a abrir no navegador, e zero fecha o preview. `teamId` vale para quem foi convidado por aquele time, e não para quem foi pelo nome. Envie só o que muda: o que não vier fica como está. Desligar, ou trocar a porta, derruba na hora quem estava usando, e vale mesmo que o resto do pedido seja recusado: 403 `access_not_offered` se a política não deixa oferecer, 409 `sandbox_outdated` ao ligar os anexos numa sandbox de antes deste recurso e 409 `port_closed` se nada atende na porta. Responde 204 |
| `POST /sandboxes/{id}/shares/{shareId}/control` | O dono dá o controle da sessão a quem a acompanha por este convite, ou troca o prazo, por `seconds` a contar de agora (de 300 até o máximo da política). Devolve `{expiresAt, connected}`. Vem desligado: 403 `drive_not_allowed`. 409 com `drive_taken` (outra pessoa já conduz a sandbox), `owner_away` (o dono não está com a sessão aberta), `guest_away` (a pessoa não está vendo agora), `sandbox_outdated` (a sandbox é de antes deste recurso), `platform_updating` (o Relay ainda é de uma versão anterior: tente em alguns minutos) ou `session_unconfirmed`. O controle acaba se o dono passa `sharing.driveIdleSeconds` sem usar a plataforma; `POST /me/login/activity` conta como uso. Token de API não dá nem recebe |
| `DELETE /sandboxes/{id}/shares/{shareId}/control` | O dono retoma o controle: quem digitava é cortado na hora e continua vendo. Repetir não é erro. Digitar no terminal faz o mesmo |
| `GET /shared-sessions` | As sessões que outras pessoas compartilharam com quem pede: título, dono, prazo, `canSuggest`, `canSeeChanges`, `canSeeAttachments`, `previewPort` (a porta que a pessoa abre, se houver) com `previewUp` (se algum programa atende nela agora) e, com o controle dado, `controlUntil`. O id é o do convite, não o da sandbox |
| `GET /shared-sessions/{id}/terminal` | Acompanha a sessão (WebSocket, só para ver): frames binários com a tela e, em texto, `{type: "size", cols, rows}`. O que o navegador enviar é descartado. Fecha com 4403 quando o acesso acaba, 4404 quando a sessão acaba, 4409 se a sandbox é antiga demais para isso, 4429 se já há gente ou janela demais e 1013 quando vale tentar de novo, com o motivo no texto |
| `GET /shared-sessions/{id}/changes` | As mudanças da sandbox, para quem o dono deixou: `{repo, branch, base, commits, files}` ou, com `path`, o diff de um arquivo. Não traz o diário dos agentes nem o que falta enviar. 403 `access_not_given` sem a permissão, 403 `access_ended` se o acesso acabou durante o pedido, 409 `sandbox_away` se a sandbox não respondeu, 429 `too_many_reads` com 6 leituras ao mesmo tempo e 503 `access_unconfirmed` sem contato com ela |
| `GET /shared-sessions/{id}/attachments` | Os anexos enviados na sessão do convite, os 200 mais novos: `{attachments: [{id, name, size, at}]}`. As mesmas recusas, e 409 `sandbox_outdated` numa sandbox de antes deste recurso |
| `GET /shared-sessions/{id}/attachments/{file}` | Baixa um anexo, pelo `id`, sempre como arquivo e sem dizer o tipo. Se o acesso acaba no meio, a conexão é abortada |
| `POST /shared-sessions/{id}/preview` | Abre no navegador a aplicação da porta que o dono escolheu: `{url}`, um link que serve uma vez, em até um minuto, a quem o usar primeiro. O endereço que ele abre é só de quem pediu. As mesmas recusas de `/changes` |
| `GET /shared-sessions/{id}/preview` | Endereço fixo dessa aplicação, para o navegador: redireciona ao link ou responde uma página que diz por que não abre |
| `GET /shared-sessions/{id}/control` | Conduz a sessão (WebSocket), com o controle dado pelo dono: a tela vem como em `/terminal`, e os frames binários do navegador são as teclas. Os de texto são descartados: o tamanho é o da tela do dono. Fecha com 4410 e o motivo quando só o controle acaba, ou quando o Relay ainda é de uma versão anterior, caso em que o controle continua valendo, e com os códigos de `/terminal` nos outros casos |
| `DELETE /shared-sessions/{id}/control` | Devolve o controle ao dono |
| `POST /shared-sessions/{id}/suggestions` | Sugere um `text` ao dono, com um convite `suggest`. Devolve a sugestão como o agente a receberia: uma linha só, com o nome na frente. Até 2.000 caracteres. 422 se o texto tem algo que não aparece para quem lê ou parece ter uma credencial |
| `GET /shared-sessions/{id}/suggestions` | As suas sugestões nesta sessão, com `state` (`pending`, `accepted`, `refused`, `expired`, `withdrawn`); as respondidas ficam por 24 horas |
| `DELETE /shared-sessions/{id}/suggestions/{suggestionId}` | Retira uma que ainda espera |
| `POST /sandboxes/{id}/suggestions/{suggestionId}/accept` | O dono aceita e o texto vai ao agente, se ele estiver parado. Leva o `digest` do texto lido; `lineEmpty: true` confirma que a linha do terminal está vazia, e `copied: true` só registra que a pessoa vai colar. `delivery` diz o que houve: `sent`, `unsent` (na linha, sem o Enter), `unknown` ou `copied` |
| `POST /sandboxes/{id}/suggestions/{suggestionId}/refuse` | O dono recusa |
| `GET /sandboxes/{id}/sessions/{name}/recording` | Se a sessão está sendo [gravada](../operations/gravar-sessoes.md), só para o dono: `{policy, available, current, last}`. `last.end` diz por que a última parou: `stopped`, `session_ended`, `session_full`, `person_full`, `platform_full`, `not_allowed` ou `lost` |
| `POST /sandboxes/{id}/sessions/{name}/recording` | Começa a gravar (201), depois de avisar quem está na sessão. 403 se a organização ou o time não deixa; 409 se a sessão não está aberta, já está sendo gravada, não há espaço, a sandbox é antiga ou a instalação não tem cofre |
| `DELETE /sandboxes/{id}/sessions/{name}/recording` | Para de gravar |
| `GET /recordings` | As gravações de quem pede, com `bytes`, `durationMs`, `end` e `expiresAt`. Ficam mesmo depois de a sandbox ser apagada |
| `GET /recordings/{id}/content` | O conteúdo, em asciicast v2, só para quem gravou |
| `GET /recordings/{id}/download` | O mesmo, num arquivo `.cast`. Sai sem cifra |
| `DELETE /recordings/{id}` | Apaga a gravação |
| `GET /organization/recordings` | Para quem administra: de quem é cada gravação, quando começou, quanto dura, quanto ocupa e quando vence. Não diz a sandbox nem a sessão, e nada abre o conteúdo |
| `GET /sandboxes/{id}/handoff` | Se o trabalho pode ser passado adiante, só para o dono: `{policy, blocked, offer}`. `blocked` é o motivo de esta sandbox não poder; `offer`, a oferta que espera resposta |
| `POST /sandboxes/{id}/handoff` | Oferece o trabalho a `email`, com o `branch`, o `commit` e o `summary`. `branch` e `commit` são o `branch` e o `sent` de `GET /changes`; a sandbox precisa estar ligada. 409 com `branch_not_sent` (o servidor de código não tem o branch), `branch_changed` (mudou desde a consulta), `unsent_work` (há trabalho que não vai, até vir `leaveUnsent: true`) ou `handoff_pending` (já há uma oferta). Vence em 7 dias |
| `DELETE /sandboxes/{id}/handoff` | Cancela a oferta |
| `GET /handoffs` | Os trabalhos que outras pessoas querem passar a quem pede: quem passou, título, repositório, branch, commit, resumo, prazo e `teams` (os times em que a sandbox nova pode ficar; ausente, qualquer um). Não traz a sandbox de origem |
| `POST /handoffs/{id}/accept` | Aceita e cria uma sandbox de quem aceita (202), com `blueprint`, `connectionId`, `teamId` e `size`, todos opcionais. O repositório e o branch vêm da oferta. Uma recusa mantém a oferta; 404 é a que não vale mais |
| `POST /handoffs/{id}/refuse` | Recusa; a oferta e o resumo são apagados |
| `GET /splits` | As tarefas divididas de quem pede, com o estado e as partes de cada uma. Aceita `state` |
| `POST /splits` | Cria uma tarefa dividida e começa (202): `title`, `repoUrl`, `blueprint` e `parts` (`title` e `text` de cada uma). Passa pelas mesmas regras de uma sandbox nova, conferidas de novo em cada parte. Só pelo navegador, como todas as rotas de `/splits` |
| `GET /splits/room` | Se uma tarefa dividida cabe agora nas sandboxes de quem pede: `parts` (obrigatório) e `separate`. Devolve `need`, `have`, `reserved` (as que as outras tarefas divididas ainda vão criar), `limit` e `missing` |
| `GET /splits/{id}` | Uma tarefa dividida: o estado, o branch, a sandbox, o gasto e o MR ou PR de cada parte e da etapa final |
| `POST /splits/{id}/confirm` | A pessoa confirma a divisão que um agente propôs, com o que ela mudou. Sem isso, nada começa. Sem `base`, as partes saem do branch padrão |
| `POST /splits/{id}/continue` | Continua a que voltou de um backup, parada |
| `POST /splits/{id}/cancel` | Cancela a tarefa inteira, com as partes que ainda iam começar |
| `POST /splits/{id}/separate` | Fica com um MR ou PR por parte, sem a etapa final |
| `DELETE /splits/{id}` | Apaga o registro de uma que já terminou. As sandboxes e os branches ficam |
| `POST /splits/{id}/parts/{part}/retry` | Refaz só uma parte, em outra sandbox e outro branch |
| `POST /splits/{id}/parts/{part}/skip` | Dispensa uma parte: as outras seguem sem ela |
| `POST /splits/{id}/parts/{part}/finish` | A pessoa dá por concluída uma parte cujo agente não avisou. O branch dela precisa ter sido enviado |
| `GET /sandboxes/{id}/brief` | O resumo com que a sandbox nasceu e de quem veio, só para o dono dela |
| `GET /sandboxes/{id}/prompt` | O pedido escolhido ao criar a sandbox (`prompt`), que a primeira sessão ainda não usou; só para o dono dela, sem token. `agent` é o que o playbook sugeriu, se houver. 404 se não há |
| `POST /sandboxes/{id}/uploads` | Envia um anexo; `?name=` é o nome do arquivo, e `?session=`, a sessão em que foi anexado: só com ela quem o dono deixar o vê |
| `POST /sandboxes/{id}/merge-requests` | Abre um MR ou PR |
| `POST /sandboxes/{id}/previews` | Link de um minuto que abre a `port` da sandbox no navegador (só o dono; ADR 0010). Responde 403 (`preview_not_allowed`) se a [política](../operations/politicas-de-seguranca.md) o desliga |
| `GET /sandboxes/{id}/previews/{port}` | Entrada do endereço fixo de uma porta: o preview manda para cá quem chega sem o cookie dele. Confere a sessão e o dono e redireciona ao link de um minuto; sem sessão, vai para a tela de entrada. Responde páginas, porque é o navegador que abre |
| `GET /sandboxes/{id}/editor` | Os [editores ligados](../operations/editor.md) à sandbox e o que as regras deixam: `allowed`, `seconds`, `limit` e `accesses`, cada um com `device`, `connections`, `lastUsedAt` e `expiresAt` (só o dono, sem token) |
| `POST /sandboxes/{id}/editor` | Cria o código que liga um editor: `code` e `expiresAt`. Serve uma vez, em até 5 minutos, e substitui o que não foi usado (só o dono, sem token). 403 (`editor_not_allowed`) com a regra desligada; 409 (`conflict`) com 4 máquinas ligadas ou a sandbox desligada |
| `DELETE /sandboxes/{id}/editor/{accessId}` | Encerra um acesso e derruba as conexões dele (só o dono, sem token) |
| `GET /sandboxes/{id}/web-editor` | O [editor no navegador](../operations/editor-no-navegador.md) da sandbox (só o dono, sem token): `allowed`, `seconds`, `memoryMb`, `idleSeconds`, `missing` (`domain` ou `image`, o que falta na instalação) e `editor`, com `id`, `status` (`starting`, `ready` ou `ended`), `url`, `expiresAt` e, no que acabou, `reason` |
| `POST /sandboxes/{id}/web-editor` | Abre o editor em segundo plano, ou devolve o que já está aberto (só o dono, sem token). 403 (`web_editor_not_allowed`) com a regra desligada; 409 (`web_editor_unavailable`) se a instalação não o oferece, ou `conflict` com a sandbox desligada |
| `DELETE /sandboxes/{id}/web-editor` | Encerra o editor e apaga o ambiente dele; o que foi salvo continua no workspace (só o dono, sem token) |
| `GET /web-editors/{id}/open` | Entrada do endereço de um editor: confere a sessão e o dono e redireciona ao link de um minuto. Se ele acabou, diz por quê. Responde páginas, porque é o navegador que abre |
| `POST /editor/access` | Do `ra-editor`: troca o `code` pela credencial de uma sandbox (`token`, `sandboxId`, `expiresAt`). 401 (`editor_access_ended`) se o código não vale |
| `DELETE /editor/access` | Do `ra-editor`: encerra o acesso da credencial, que vai em `Authorization: Bearer` |
| `GET /editor/connect` | Do `ra-editor`: WebSocket com o SSH da sandbox, com a mesma credencial. 409 (`sandbox_outdated`) numa sandbox criada antes desta versão, ou `editor_connections` com 8 conexões abertas |
| `GET /blueprints` | Lista |
| `GET /blueprints/{id}` | Detalhe, com versões e `can` |
| `PUT /blueprints/{id}` | Salva uma versão (202: a imagem é construída depois). Se o teste lê um repositório que outra pessoa escolheu, `testRepo` diz qual quem salva viu; 409 se não for ele |
| `DELETE /blueprints/{id}` | Apaga |
| `POST /blueprints/{id}/duplicate` | Duplica; a cópia do que veio de um time fica nele ou só com a pessoa, como ao salvar |
| `DELETE /blueprints/{id}/versions` | Volta ao original |
| `GET /blueprints/{id}/versions/{n}/findings` | Falhas da imagem de uma versão, das mais graves para as menos. `group` diz de onde vêm: `own` (da versão), `base` (da imagem da plataforma) ou `excepted` (com exceção em vigor) |
| `GET /blueprints/{id}/network` | Destinos da internet do blueprint. Sem `restricted`, valem os da organização; com ele e `hosts` vazio, as sandboxes só falam com o agente. O `status` de cada um é `active`, `pending` (pedido, à espera), `team` (só as sandboxes dos times em `teams` o alcançam) ou `outside` (a organização não libera). `granted` traz os destinos liberados só a ele, com o prazo. `warnings` diz o que pode deixar de funcionar |
| `PUT /blueprints/{id}/network` | Restringe os destinos (`hosts`, até 50), inclusive os das sandboxes abertas (sem token). `revision` é a da lista lida, ou 0. 409 `network_list_changed` se outra pessoa a mudou; 409 `network_not_identified` se a plataforma ainda não reconhece de qual sandbox vem o tráfego |
| `DELETE /blueprints/{id}/network` | Volta aos destinos da organização; `?revision=` é a da lista lida (sem token) |
| `POST /blueprints/{id}/versions/{n}/scan` | Pede para verificar a imagem de novo; no máximo uma vez a cada 10 minutos |
| `GET /blueprints/{id}/upkeep` | [Manutenção](../operations/manutencao-dos-blueprints.md): se cada versão é testada antes de valer, com que repositório e quem empresta a conta; se a imagem é refeita sozinha (`refresh`), quando (`cron`, `timeZone`, `nextRunAt`) e por que parou (`paused`). `workspace` diz se o workspace salvo também é atualizado. `refreshable` diz se há o que refazer; `saved`, se o blueprint guarda um workspace; e `inForce` traz os arquivos em vigor, com o resumo deles (`digest`). O repositório só aparece para quem edita, e `connectionId`, só para quem a empresta |
| `PUT /blueprints/{id}/upkeep` | Muda a manutenção. Quem escolhe o repositório empresta a própria conta de código; `assume` a põe no lugar da de outra pessoa, e também confirma e retoma o que parou. `refresh` exige `test`, no máximo uma vez por dia, e só quem empresta a conta o liga; 422 `upkeep_not_supported` sem um Dockerfile em vigor nem um workspace salvo. `workspace` exige `refresh`, `repoUrl` e um workspace salvo; sem Dockerfile, é obrigatório. Ligar `refresh`, assumi-lo ou retomá-lo leva em `filesDigest` o `inForce.digest` que a pessoa leu; 409 se os arquivos em vigor já são outros. Desligar, assumir ou trocar o repositório ou a conta cancela a atualização em curso (quem edita; sem token) |
| `GET /blueprints/{id}/workspace` | O tamanho do workspace salvo, em bytes; `shared` diz se uma cópia divide o disco com o original. 404 se o blueprint não guarda um workspace (quem edita; sem token) |
| `GET /blueprints/{id}/runs` | As 20 últimas rodadas da manutenção, sem a saída |
| `GET /blueprints/{id}/runs/{run}` | Uma rodada; a saída (`log`) só vem para quem edita |
| `POST /blueprints/{id}/runs` | Testa agora a versão em vigor, com `{"kind":"test"}`, ou refaz a imagem dela e a publica se passar no teste, com `{"kind":"image"}`. `{"kind":"workspace"}` também leva o workspace salvo ao código de agora e o salva de novo (202; quem edita; sem token). `testRepo` vale como ao salvar. 409 `trial_running` se já há uma em curso |
| `DELETE /blueprints/{id}/runs/{run}` | Cancela a rodada em curso; a versão dela não passa a valer (quem edita; sem token) |
| `GET /image-exceptions` | Exceções de segurança que alcançam o que a pessoa vê, com as vencidas e as revogadas |
| `POST /image-exceptions` | Aceita uma falha (`vulnId` e `package`) ou uma imagem não verificada, com motivo e de 1 a 90 `days` (administrador; sem token) |
| `DELETE /image-exceptions/{id}` | Encerra antes do prazo (administrador; sem token) |
| `GET /image-security` | Chave de assinatura, base de falhas, imagem base e, se houver, a do navegador das sandboxes (administrador; sem token) |
| `POST /image-security/signing-key/rotate` | Troca a chave que assina as imagens; com `leaked`, a anterior deixa de valer na hora (administrador; sem token) |
| `GET /image-cleanup` | A [limpeza das imagens](../operations/limpeza-de-imagens.md): modo, última lista e recuperação do disco (administrador; sem token) |
| `PUT /image-cleanup` | Escolhe o `mode` (`off`, `report` ou `delete`, que exige um relatório antes) e a `compactHour`, em `timeZone`, em que o registry pode parar (administrador; sem token) |
| `DELETE /image-cleanup/leftovers` | Apaga agora a imagem `ref` da lista; 409 se algo voltou a usá-la (administrador; sem token) |
| `POST /image-cleanup/compact` | Pede a recuperação do disco do registry do cluster; 409 sem `registry.compact.enabled` (administrador; sem token) |
| `GET /blueprint-proposals` | Propostas dos agentes |
| `POST /blueprint-proposals/{id}/approve` | Aprova. Se a proposta muda um blueprint, `?testRepo=` vale como ao salvar |
| `DELETE /blueprint-proposals/{id}` | Recusa |
| `GET /tasks` | Tarefas abertas por gatilhos e agendamentos; `task:follow` em `can` diz quem abre a sessão, e `board`, em que etapa do quadro ela está |
| `GET /queue` | O que [espera para começar](../operations/tarefas-em-espera.md) nos gatilhos da pessoa e nos dos times que ela mantém: `kind` (`task`, `review` ou `fix`), `reason` (`limit`, `team_limit`, `team_budget`, `check`, `restored` ou `other`), `since` e, só nas tarefas, `position` entre as do mesmo gatilho e `deadline`. Pede `triggers:write` |
| `POST /tasks/{id}/cancel` | Tira da fila uma tarefa que ainda não começou (204); 409 se ela já começou ou já saiu |
| `POST /tasks/{id}/confirm` | Deixa começar uma tarefa que voltou de um backup (204); só quem pode executar o gatilho |
| `POST /triggers/{id}/queue/cancel` | Tira da fila todas as tarefas do gatilho ou agendamento; `count` diz quantas |
| `POST /triggers/{id}/queue/confirm` | Deixa começar as que voltaram de um backup; `count` diz quantas |
| `GET /triggers` | Lista; `blocked` diz por que o gatilho está parado: uma lista, a conta que se perdeu ou ninguém que o comande. `teamAccount` é o usuário da conta do time com que ele age (ausente, é uma do dono), `commanders`, quem comanda o agente (só para o dono), e `ignoredUsers`, os liberados que são contas do time e não comandam. Um token de API não recebe `teamAccount` nem `ignoredUsers`. `variablesMode` (`none`, `named` ou `all`) diz quais [variáveis do dono](../operations/variaveis.md#nas-tarefas-de-issues-e-agendamentos) as tarefas recebem, e `variables`, com os nomes, só vem para ele, no navegador |
| `POST /triggers` | Cria; a resposta traz o segredo, menos para um token de API. `repoUrl` é obrigatório sem `source`. `teamId` o põe num time, e as sandboxes dele também ficam nesse time. `agent` escolhe um agente homologado para as tarefas (vazio, o do ambiente). `connectionId` escolhe a conta de código com que ele age (vazio, a do repositório; num time, a dele vem antes da pessoal, menos para um token de API). 412 `connection_without_commander` se a conta é do time e ninguém pode comandar o agente. `review: {"everyPush": false}` liga o [revisor de código](../operations/revisor-de-codigo.md), e `fix: {"attempts": 2}`, a [correção do CI](../operations/correcao-do-ci.md), de 1 a 5 tentativas; os dois, só num gatilho de repositório. `prints: {"max": 3, "audience": "project"}` deixa o agente [publicar prints](../operations/navegador.md#deixar-o-agente-publicar), de 1 a 10 por MR, só no GitLab e se a regra `sandbox.publishPrints` deixar (403). `audience` repete o que `GET /print-audience` disse: se faltar, 422 com o valor de hoje; se mudou, 409. `playbook` entra no lugar de `instructions`: `id`, `version`, `values` e, em `event`, os campos que vêm de `title`, `body` ou `url`. O playbook de um time só vale num gatilho dele (422). `variables: {"mode": "named", "names": ["DEPLOY_KEY"]}` escolhe as variáveis do dono que as tarefas recebem; sem ele, nenhuma. Um token de API só cria com nenhuma (403 `token_not_allowed`), e a regra `sandbox.taskVariables` desligada recusa as outras (422) |
| `PATCH /triggers/{id}` | Muda `allowedUsers` e `connectionId` (só o dono: é a conta dele que se empresta, e um token de API não a troca; as sandboxes das tarefas acompanham a troca), `instructions`, `listen`, `mention`, `agent` e `warm` (sandboxes de reserva, de 0 a 2: ficam clonadas, preparadas e desligadas à espera das tarefas; cada uma conta no limite de sandboxes do dono e não aparece na lista). `review` liga ou muda o revisor, e `reviewOff: true` o desliga; `fix` e `fixOff: true` fazem o mesmo com a correção do CI, e `prints` e `printsOff: true`, com os prints do agente. `waitDays`, de 1 a 90, é por quantos dias uma tarefa espera na fila. `playbook` troca o playbook ou a versão (só o dono) ou os valores (409 se ele mudou desde que você leu); `instructions` o solta. 403 `token_not_allowed` para um token de API, se o gatilho age com a conta do time. `variables` troca a escolha: só o dono, pelo navegador. Fechar alcança as sandboxes que já existem; abrir vale para as próximas. Na leitura, `unreviewed: true` marca a que veio da atualização e o dono ainda não reviu |
| `GET /print-audience` | Quem veria os prints que o agente publicasse, antes de criar o gatilho: `?repoUrl=`, `teamId` e `connectionId`, como em `POST /triggers`. Responde `{audience}`: `project`, `internal`, `link` ou `public`. Só pelo navegador |
| `GET /triggers/{id}/print-audience` | O mesmo, para um gatilho que existe, com a conta dele. Para quem pode mudá-lo |
| `GET /triggers/{id}/reviews` | As últimas 20 revisões de MRs e PRs, com `state` (`waiting`, `starting`, `running`, `publishing`, `done` ou `failed`), `detail` (por que espera ou falhou), `commit` e quantos `comments` |
| `GET /triggers/{id}/webhook` | Endereço e segredo, só para o dono |
| `GET /triggers/{id}/boards` | Quadros do repositório, lidos na hora com a conta do gatilho (412 `connection_without_commander` se ela é a do time e o dono não tem uma pessoal no servidor), com as colunas e, em `suggested`, a de nome parecido para cada etapa. Só para o dono, como as três seguintes. As quatro respondem 403 `token_not_allowed` a um token de API, se o gatilho age com a conta do time |
| `POST /triggers/{id}/flow/check` | Confere um acompanhamento sem ligá-lo: `problems` impede, `warnings` não, `queued` conta os cartões que já estão na fila |
| `PUT /triggers/{id}/flow` | [Acompanha as tarefas por um quadro](../operations/trabalhar-pelo-quadro.md): `boardId`, `stages` (o ID da coluna de cada etapa: `queue`, obrigatória, `working`, `waiting`, `review`, `done` e `failed`), `anyMover` e `startQueued`. O gatilho passa a trazer `flow` e, se o cartão não puder andar, o motivo em `flowError` |
| `DELETE /triggers/{id}/flow` | Deixa de acompanhar; as tarefas continuam |
| `DELETE /triggers/{id}` | Apaga |
| `GET /schedules` | Tarefas agendadas, com `blocked` e `teamAccount`, como nos gatilhos |
| `POST /schedules` | Cria; aceita `agent`, `teamId`, `connectionId` e `playbook`, como os gatilhos, mas sem `event`. `variables`, como nos gatilhos |
| `PUT /schedules/{id}` | Altera, pausa ou retoma; só o dono troca o `teamId` e o `connectionId` (vazio, segue o atual; um token de API não troca a conta). Trocar o `teamId` de um que usa a conta do time exige `connectionId`. Nesse, um token de API só pausa: envie os campos como estão, com `paused`; qualquer outra mudança, ou retomar, responde 403 `token_not_allowed`. `variables` ausente deixa a escolha como está; a nova vale também na sandbox das próximas execuções, nas sessões novas |
| `POST /schedules/{id}/run` | Executa agora (202) |
| `DELETE /schedules/{id}` | Apaga |
| `GET /memories` | Notas, sem o conteúdo |
| `POST /memories` | Cria; com `teamId`, os agentes nas sandboxes do time também a leem |
| `GET /memories/{id}` | Nota completa |
| `PUT /memories/{id}` | Altera |
| `DELETE /memories/{id}` | Apaga |
| `GET /memory-settings` | Se os agentes usam a memória |
| `PUT /memory-settings` | Liga ou desliga |
| `GET /secrets` | Nomes dos segredos, nunca os valores |
| `PUT /secrets/{name}` | Grava |
| `DELETE /secrets/{name}` | Apaga |
| `GET /variables` | [Variáveis da pessoa num repositório](../operations/variaveis.md): `{items: [{id, name, repo, createdAt, updatedAt}], limit}`. O valor nunca volta |
| `PUT /variables` | Guarda `{name, value, repo}`; se já existe uma com o nome no mesmo repositório, troca o valor. `repo` é a URL ou `servidor/caminho` de um repositório, e não de um grupo |
| `DELETE /variables/{id}` | Apaga |
| `GET /teams/{id}/variables` | Nomes das variáveis do time, para quem é dele e para a administração. `enabled` diz se as sandboxes as recebem e quem decidiu; `savedBy` só vem para quem cuida delas |
| `PUT /teams/{id}/variables` | Guarda uma, como em `PUT /variables`; sem `repo`, vale em todos (maintainer do time ou administrador). Responde 409 se as variáveis de time estão desligadas |
| `DELETE /teams/{id}/variables/{variableId}` | Apaga, mesmo com elas desligadas (maintainer do time ou administrador) |
| `GET /sandboxes/{id}/variables` | De onde vem cada variável da sandbox, para a dona: `items` com `name`, `from` e `over` (as de mesmo nome que cederam), cada origem com `scope` (`own_repo`, `own`, `team_repo` ou `team`) e `repo`. `teamOff` diz que as do time estão desligadas, e `outdated`, que a sandbox é antiga e só recebe as da pessoa que valem em todos os repositórios. Numa sandbox de tarefa, `task` traz a escolha (`mode`), se a regra a fechou (`off`), as liberadas (`freed`) e as da pessoa que não chegam (`held`) |
| `PUT /sandboxes/{id}/variables/{name}` | [Libera para esta sandbox](../operations/variaveis.md#nas-tarefas-de-issues-e-agendamentos) uma variável da pessoa que a tarefa não recebe; só o dono. O nome não precisa existir ainda. 409 na sandbox que a pessoa abriu, que já recebe todas, e 422 com a regra `sandbox.taskVariables` desligada |
| `DELETE /sandboxes/{id}/variables/{name}` | Desfaz a liberação |
| `GET /notifications` | Onde a pessoa recebe os avisos (`{googleChat: bool}`); o webhook não volta |
| `PUT /notifications/google-chat` | Liga os avisos num espaço do Google Chat (`{url}`, só `https://chat.googleapis.com/v1/spaces/.../messages`). Manda uma mensagem de boas-vindas e só guarda o webhook, no cofre, se o espaço aceitar (422 se recusar) |
| `DELETE /notifications/google-chat` | Desliga os avisos |
| `GET /chat/channels` | Os serviços da [conversa pelo chat](../operations/conversa-pelo-chat.md) (administrador): `{items: [{service, name, configured, enabled, app, endpoint, people, receivedAt, sentAt, failedAt, failure}]}`. `endpoint` é o que se cadastra no serviço. Nenhum segredo volta |
| `PUT /chat/channels/{service}` | Liga, desliga ou troca os segredos de `slack` (`signingSecret` e `botToken`) ou `google-chat` (`serviceAccount`), com `{enabled, secrets}`. O serviço confere os segredos antes de eles serem guardados no cofre (422 se recusar); o que não vier fica como está. Os de outro app desfazem as contas ligadas |
| `POST /chat/channels/{service}/test` | Confere os segredos guardados com o serviço |
| `DELETE /chat/channels/{service}` | Apaga o canal, os segredos e as contas ligadas |
| `GET /agent-logins` | De que conta é o login de cada agente de quem pede ([guia](../operations/login-dos-agentes.md)): `{confirm, items: [{agent, name, state, account, previous, hint, fresh, odd, seenAt, askedAt}]}`. `state` é `apart` (não divide o login), `unchecked` (divide, e a plataforma não sabe ler a conta), `none`, `known`, `unknown` ou `asked` (mudou, e espera a resposta). Com `fresh`, não havia login antes; com `odd`, há ali o que não é um login, e só dá para apagar. `confirm` diz se a organização manda perguntar |
| `POST /agent-logins/{agent}/confirm` | "Fui eu": aceita a conta que a pessoa viu, `{account}` (409 se ela mudou de novo). Só pelo navegador |
| `POST /agent-logins/{agent}/erase` | "Não fui eu": apaga o login daquela conta, `{account}` (409 se o guardado já é de outra). Só pelo navegador |
| `GET /chat/accounts` | Os canais ligados e a conta de quem pede em cada um: `{items: [{service, name, app, linked, as, id, linkedAt}], content}`. `id` é o identificador da conta no serviço. `content` diz se a organização deixa conversar |
| `POST /chat/accounts/{service}/code` | Gera o código que a pessoa manda ao app, `{code, expiresAt}`: vale 10 minutos e uma vez, e cancela o anterior |
| `DELETE /chat/accounts/{service}` | Desliga a conta de quem pede |
| `POST /api/hooks/chat/{service}` | Recebe as mensagens do serviço, que prova quem é com a assinatura dele (401 sem ela). Fora de `/v1`, como os outros webhooks |
| `GET /connections` | Contas de código de quem pede (`id`, `provider`, `name`, `baseUrl`, `username`, `scopes`, `default`, `repositories`). `auth` diz se a conta usa um token pessoal (`token`) ou a [aplicação do servidor](../operations/conectar-por-oauth.md) (`oauth`), e `reconnect`, por que precisa ser conectada de novo (`refused`, `app_gone` ou `restored`). O token nunca volta |
| `POST /connections` | Conecta uma conta: `provider` (`gitlab` ou `github`), `token` e `repositories` (a [lista de repositórios](#listas-de-repositórios) em que ela pode ser usada); opcionais, `baseUrl` (o endereço sugerido), `name` ("usuário em servidor"), `scopes` (grupos ou organizações para os quais ela é a preferida, como `acme` ou `acme/web`) e `default`. O token é conferido no servidor antes (422 `<provider>_rejected` se ele recusar). Até 20 por pessoa. Se a organização exige a aplicação (`policy.personalTokensOff`), responde 409 `personal_tokens_off` |
| `GET /connections/match` | Qual conta o repositório de `repoUrl` usaria: `connectionId`, ou `reason` (`not_connected`, `connection_ambiguous`, `repository_not_allowed`), e `candidates`, as contas do servidor dele. `blocked` diz qual lista não libera o repositório (vazio, todas liberam), contando o time de `teamId` e a conta de `connectionId`, se vierem. Com `teamId`, entram as contas do time liberadas para o repositório (com `teamId` em cada uma). `unattended=true` é um gatilho ou agendamento: num novo, a do time vem antes; `existing=true` é um recurso que já existe, em que ela não entra sozinha |
| `GET /connections/servers` | Servidores em que dá para conectar uma conta (`provider`, `name` e `baseUrl`, o endereço sugerido), em `items`. `apps` traz os que têm aplicação cadastrada (`id`, `provider`, `baseUrl` e, no GitHub, `installUrl`), e `tokensOff` diz que a organização não aceita token pessoal novo |
| `PATCH /connections/{id}` | Muda `name`, `scopes`, `default`, `token` e `baseUrl`; o id e quem usa a conta não mudam. `baseUrl` novo exige `token` e, se a conta tem uma lista de repositórios, a lista nova. `repositories` ausente mantém a atual; para trocá-la, leva também [`previous`](#listas-de-repositórios). Se a conta passar a ser de outro usuário ou servidor, responde 409 `identity_change` até vir `confirm: true` |
| `DELETE /connections/{id}` | Apaga a conta e a credencial. Quem a usava passa a pedir outra (`connection_gone`). Responde `{revocation}`: `revoked` se o acesso acabou também no servidor de código, `failed` se ele não confirmou, e `manual` no token pessoal, que só a pessoa revoga |
| `POST /connection-authorizations` | Começa a conectar pela [aplicação do servidor](../operations/conectar-por-oauth.md) e devolve `{url}`, a página do servidor em que a pessoa autoriza. Uma conta nova leva `appId` e `repositories` (e, opcionais, `name`, `scopes` e `default`); `connectionId` dá outra autorização a uma que existe, e ela continua a mesma. Vale por 10 minutos, uma vez e só nesta sessão |
| `GET /connection-authorizations/{id}` | Como a autorização terminou: `state` (`waiting`, `connected`, `confirm` ou `failed`), `message` e `connection`. O id chega na volta, em `?connection=`. Vencida, usada em outra sessão ou de outra pessoa: 410 `authorization_expired` |
| `POST /connection-authorizations/{id}/confirm` | Em `confirm`, aceita que a conta passe a ser do usuário que autorizou |
| `DELETE /connection-authorizations/{id}` | Desiste da autorização e a revoga no servidor |
| `GET /code-apps` | Aplicações dos servidores de código (administrador), em `items`: `id`, `provider`, `baseUrl`, `clientId`, `slug`, `installUrl`, `accounts` (quantas contas autorizou) e `hasKey` (se há a chave privada do GitHub App). `callbackUrl` é o endereço de retorno a cadastrar nelas. O segredo e a chave nunca voltam |
| `POST /code-apps` | Cadastra a de um servidor (administrador): `provider`, `clientId`, `clientSecret` e, opcionais, `baseUrl`, `slug` (o nome do GitHub App) e `privateKey` (a chave privada dele, em PEM, conferida com o GitHub; com ela, o `slug` vem de lá). Uma por servidor (409) |
| `PATCH /code-apps/{id}` | Troca `clientSecret`, `privateKey` ou `slug` (administrador). O servidor e o id não mudam: os tokens das contas são da aplicação |
| `DELETE /code-apps/{id}` | Apaga a aplicação (administrador). As contas que ela autorizou ficam e precisam ser conectadas de novo |
| `GET /connections/{id}/usage` | O que usa a conta: `sandboxes` e `triggers` (com `schedule` nos agendamentos) |
| `GET /connections/{id}/repositories` | Procura, com o token da conta, os repositórios que ela alcança: `search` (até 100 caracteres), `page` e `teamId`. Responde `{items: [{name, url, allowed}], nextPage}`; `allowed` diz se as listas o liberam. Uma página pode vir vazia e ainda ter `nextPage`. Só o dono, e só pelo navegador |
| `POST /connections/{id}/repositories/impact` | O que usa a conta e perderia o repositório com a lista enviada, no formato de `usage`; não muda nada |
| `GET /connections/{id}/permissions` | Confere ao vivo o que o token permite (`{kind, permissions: [{key, state, detail}]}`, com `state` `granted`, `missing` ou `unknown`). Num token fine-grained do GitHub, sonda os repositórios das automações da pessoa que usam a conta com pedidos incompletos, que não criam nada |
| `GET /limits` | Tempos, limites e catálogo de tamanhos (administrador). `usage` conta as sandboxes ligadas, suspensas, com data para serem apagadas (`scheduled`) e guardadas por terem, ou poderem ter, trabalho não enviado (`held`) |
| `POST /limits/preview` | O efeito dos valores enviados, sem salvar: quantas seriam suspensas (`suspended`), avisadas e apagadas em 7 dias (`deleted`), apagadas sem aviso por serem de tarefas concluídas, com tudo enviado, no prazo que já valia (`silent`), guardadas mesmo assim (`held`), que mudariam de recursos ao retomar (`resized`), e quantas pessoas já têm mais ligadas que o limite (`overRunning`) |
| `GET /policy` | Os valores em vigor para quem pede, cada um com a origem (`installation`, `organization` ou `team`). Com `teamId`, os do time. `authorship` é a [identificação do agente no git](../operations/autoria-no-git.md). Traz também o que vale das outras regras: `maintainersEdit`, `webhooks`, `git`, `sandbox`, `teamAccounts`, `boardMovers` e `sharing`. `budget` só vem quando o time atingiu o orçamento e impede novas sandboxes: o mês e `returnsOn`, o dia em que volta |
| `GET /policy/docker` | Quantas sandboxes têm Docker, `{"sandboxes": 3}` (administrador). Com `teamId`, só as do time. Elas o mantêm se a regra o proibir; as de reserva não contam |
| `GET /policy/web-editor` | Quantos editores no navegador estão abertos, `{"editors": 2}` (administrador), e `missing` (`domain` ou `image`) se falta algo na instalação para oferecê-los. Com `teamId`, só os do time. Eles são encerrados se a regra os proibir |
| `PUT /limits` | Altera. O campo ausente fica como está; `sizes`, se vier, substitui o catálogo inteiro, e `[]` o esvazia |
| `DELETE /limits` | Volta ao padrão |
| `GET /agents` | Agentes que a plataforma conhece, com os homologados e o padrão marcados (todos veem, para escolher na sessão) |
| `PUT /agents` | Homologa: `enabled` (ids) e `default` (administrador) |
| `DELETE /agents` | Volta aos da instalação: os que vêm com a plataforma, com o Claude Code como padrão |
| `POST /agents/custom` | Cadastra um agente (administrador): `id`, `name`, `args` (executável e opções), `base`, `prompt` (`argument`, `option` com `promptFlag`, `none`), `hosts`, `env`, `install`, `installHosts` (destinos só da instalação), `login` (comando de login, com o mesmo executável) e `stateEnv` (variável da pasta de estado). Nasce fora da homologação. Com `login`, a lista de agentes ganha a entrada `<id>-login` (`loginOf` diz de quem é), que acompanha a homologação do agente e não é alterada nem homologada sozinha. Com `install`, a instalação roda em segundo plano: `build` vai de `building` a `ready` ou `failed`, com o fim da saída em `buildLog` (só para o administrador); só depois de `ready` o agente pode ser homologado |
| `PUT /agents/custom/{id}` | Altera um agente cadastrado; passos novos, ou salvar depois de uma falha, reinstalam. Recusa com 409 durante uma instalação |
| `DELETE /agents/custom/{id}` | Apaga um agente cadastrado e o tira da homologação; o padrão não sai |
| `GET /organization` | Nome e regras (`policy`) da organização |
| `PUT /organization` | Altera (administrador). `policy.maintainersEdit` (desligada) diz se os maintainers alteram, retomam e executam o que é dos colegas de time; suspender e apagar eles sempre podem. `policy.noWebhooks` fecha os [webhooks](webhooks.md) de time e pessoais ao que é de um time; vale se a organização ou o time a ligar. `policy.boardMovers` (desligada) permite que um gatilho obedeça a [quem move cartões no quadro](../operations/trabalhar-pelo-quadro.md#quem-comanda), e um time a recusa com `policy.noBoardMovers`. Sem `noWebhooks` ou `boardMovers` no pedido, fica o valor atual; sem `maintainersEdit`, ela é desligada. `policy.authorship` é a [identificação do agente no git](../operations/autoria-no-git.md): `commit`, `mergeRequest`, `comment` e `sessionLink` (booleanos), `label` e `teamsChange`. Sem `authorship`, fica como está; quando vem, substitui a anterior inteira, e o campo ausente nela volta ao padrão. `policy.teamAccounts` (desligada) permite as [contas de código dos times](../operations/contas-de-time.md), e `policy.teamAccountsAnyRepo` (desligada), que a lista delas seja "todos"; ausentes, ficam como estão. `policy.personalTokensOff` (desligada) recusa token pessoal novo nas contas das pessoas: elas conectam [pela aplicação do servidor](../operations/conectar-por-oauth.md#exigir-a-aplicação); os que já existem continuam. `policy.git`, `policy.sandbox`, `policy.review` e `policy.fix` são as [políticas de segurança](../operations/politicas-de-seguranca.md) e seguem a mesma regra. Com a `revision` lida no `GET`, responde 409 se o nome ou as regras mudaram desde então; sem ela, grava por cima |
| `GET /organization/policy-file` | As [regras de segurança num arquivo](../operations/politicas-de-seguranca.md#perfis-prontos-e-arquivo) (administrador), com o valor de todas. Com `profile=standard` ou `restricted`, as do perfil pronto |
| `POST /organization/policy-file/compare` | O que mudaria, sem mudar nada (administrador). Envie `profile` ou, em `file`, o texto do arquivo. Responde `changes` (`rule`, `from`, `to` e `direction`: `loosened`, `tightened` ou `changed`), `kept` (as regras que o arquivo não traz), `stricter` (as que já são mais fechadas que no perfil Restrito, que só fecha), `same` (quantas já estão iguais), `blockedBlueprints` (quantos blueprints em uso deixariam de abrir sandboxes novas, pela imagem deles) e a `revision`. Um arquivo que a plataforma não entende por inteiro é recusado com 422, dizendo onde |
| `POST /organization/policy-file/apply` | Aplica tudo ou nada (administrador). Leva o mesmo que `compare` e a `revision` dela; se as regras mudaram desde então, ou o arquivo é outro, 409 e nada é aplicado. `needsOwnFactor` na comparação avisa que o apply responderia 409 `second_factor_needed` |
| `GET /organization/repositories` | Lista de repositórios da organização (administrador) |
| `PUT /organization/repositories` | Troca a lista inteira (administrador); vale na hora |
| `POST /organization/repositories/impact` | Quantas `sandboxes`, `triggers` e `schedules` perderiam o repositório com a lista enviada; não muda nada |
| `GET /teams` | Times de quem pede; o administrador vê todos |
| `POST /teams` | Cria (administrador) |
| `GET /teams/{id}` | Detalhe |
| `PUT /teams/{id}` | Nome e `policy`, que só restringe a da organização (administrador). O que falta em `policy` segue a mesma regra de `PUT /organization`. `policy.limits` encurta tempos (`idleSuspend`, `doneSuspend`, `doneKeep`, `keepSuspended`, `keepOnMax`, `printKeep`) e escolhe entre os tamanhos (`sizes`, os nomes): dentro dele, o campo ausente herda, e o que ampliaria não tem efeito. Sem `policy.limits`, os limites do time ficam como estão. `policy.authorship` segue as mesmas regras da organização, com o campo ausente herdando dela, e só vale se ela ligou `teamsChange`. `policy.noTeamAccounts` recusa as contas de código do time que a organização permite. `policy.git` e `policy.sandbox` só fecham o que a organização deixou aberto. `revision` é como a da organização |
| `DELETE /teams/{id}` | Apaga (administrador), com as contas de código dele; os recursos voltam a ser pessoais do dono. Se o cofre não responder, nada é apagado (502) |
| `GET /teams/{id}/members` | Membros |
| `POST /teams/{id}/members` | Inclui uma pessoa que já entrou na plataforma, pelo `email`, com `role` `maintainer` ou `member` |
| `PUT /teams/{id}/members/{userId}` | Muda o papel no time |
| `DELETE /teams/{id}/members/{userId}` | Tira do time; os recursos dessa pessoa no time voltam a ser só dela |
| `GET /teams/{id}/connections` | [Contas de código do time](../operations/contas-de-time.md), sem o token (quem é dele e o administrador). `rules` diz se ele pode ter contas (`enabled`) e se a lista de uma pode ser "todos" (`anyRepo`); `createdBy` só vem para quem cuida das contas |
| `POST /teams/{id}/connections` | Cadastra (maintainer e administrador), com o corpo de `POST /connections`. 409 `personal_account` se alguém usa a conta como pessoal, até vir `confirm`; 409 `conflict` com as contas de time desligadas ou no limite de 10 |
| `PATCH /teams/{id}/connections/{connectionId}` | Muda o nome, a lista ou o token, como `PATCH /connections/{id}` |
| `DELETE /teams/{id}/connections/{connectionId}` | Apaga a conta e o token dela no cofre; o que a usava pede outra |
| `GET /teams/{id}/installations` | Onde a pessoa pode usar um [GitHub App instalado](../operations/robo-por-github-app.md) como conta do time (maintainer e administrador), em `items`: a aplicação, `connected` (se a conta da própria pessoa foi conectada por ela) e `installations` (`id`, `account`, `suspended`). Se as de uma aplicação não puderam ser lidas, `problem` diz por quê, e as outras vêm normalmente |
| `GET /teams/{id}/installations/{installationId}/repositories` | Os repositórios da instalação que a pessoa administra, em `items`; `appId` é a aplicação. `more` diz que há outros |
| `POST /teams/{id}/installations` | Cadastra no time a conta do App instalado: `appId`, `installationId`, `repositories` (um a um, sem grupos nem todos) e, opcionais, `name`, `scopes` e `default`. 422 se a pessoa não administra algum dos repositórios; 409 com a instalação suspensa |
| `PUT /teams/{id}/connections/{connectionId}/installation` | Passa a conta para o App instalado, ou confirma a instalação de uma que parou, com `appId`, `installationId` e `repositories` (a lista inteira, provada de novo). A conta continua a mesma para sandboxes e gatilhos. 409 `identity_change` se ela passaria a ser de outro usuário, até vir `confirm` |
| `GET /teams/{id}/connections/{connectionId}/permissions` | O que o token permite (maintainer e administrador). Numa conta por App, `unchecked` é quantos repositórios das automações ficaram sem conferir |
| `GET /teams/{id}/connections/{connectionId}/usage` | Sandboxes, gatilhos e agendamentos que usam a conta, com `owner` (maintainer e administrador) |
| `GET /teams/{id}/connections/{connectionId}/repositories` | Procura repositórios (`search`, `page`). Quem só é membro recebe apenas os liberados, em uma página, sem aviso do que ficou de fora. Numa conta por App, `more` diz que a instalação tem repositórios demais e que faltam alguns |
| `POST /teams/{id}/connections/{connectionId}/repositories/impact` | O que uma lista nova pararia (maintainer e administrador) |
| `GET /teams/{id}/network` | [Destinos da internet do time](../operations/rede.md#destinos-de-um-time): `hosts`, com o prazo, e `waiting`, os pedidos à espera (quem é dele e o administrador, sem token) |
| `DELETE /teams/{id}/network/{host}` | Encerra a liberação do time (administrador); as conexões abertas caem em até 20 segundos |
| `GET /teams/{id}/repositories` | Lista de repositórios do time (quem é dele e o administrador) |
| `PUT /teams/{id}/repositories` | Troca a lista inteira (administrador); vale junto com a da organização |
| `POST /teams/{id}/repositories/impact` | Como o da organização, só com o que está no time |
| `GET /access` | Como se entra na plataforma (administrador) |
| `PATCH /access` | Liga ou desliga o login com senha (`local`) |
| `GET /access/providers` | Provedores de login |
| `POST /access/providers` | Cadastra |
| `PUT /access/providers/{id}` | Altera |
| `DELETE /access/providers/{id}` | Remove, com as ligações dos grupos e o SCIM dele |
| `GET /access/groups/{provider}` | Que [grupos do provedor](../operations/grupos-do-login.md) dão que times: `source` (`login` ou `scim`), `claim`, `adminGroup`, `links` e `revision`. `scim` diz se o provedor pode mandar grupos, e `received` traz os que mandou, com quantos membros não entram e por quê (`pending` e `issues`: `unknown`, `conflict`, `off` ou `waiting`). No SCIM, `groupId` e `adminGroupId` são o `id` do grupo recebido. `stopped` diz por que não valem agora: `absent` (a instalação não tem mais esse login), `moved` (o endereço do provedor mudou), `disabled` ou `scim_off` (os grupos vêm do SCIM, e ele está desligado). `problem` e `problemAt` aparecem se o último login veio sem os grupos. `provider` é o ID do provedor, ou `sso` para o da instalação |
| `PUT /access/groups/{provider}` | Troca tudo de uma vez: `{source, claim, adminGroup, adminGroupId, links: [{group, groupId, teamId, role}], revision}`. Com `revision`, 409 se as regras ou o endereço do provedor mudaram desde a leitura. Sem `source`, fica a origem que está; se ela é o SCIM, 409 se uma ligação não traz `groupId`. Do login, vale a partir do próximo de cada pessoa; do SCIM, quem está nos grupos entra na hora, e quem ficou sem ligação sai no próximo login. 409 também se um grupo recebido não existe mais com aquele nome |
| `GET /access/scim/{provider}` | O [SCIM](../operations/contas-pelo-provedor.md) do provedor: `url`, `enabled`, `claim`, `maxBlocksPerHour`, `maxLeavesPerHour`, `tokens` (sem o valor), `total`, `off`, `lastChangeAt`, `problem` e quem pede atenção (`attention`, até 50 de cada situação, e `pending`, com quantas são). As situações são `lost`, `conflict`, `restored`, `unmanaged`, `other_account` e `waiting`; `userId` é a conta em questão, ou a parecida em `lost`. `stopped` é `absent` ou `moved` |
| `PUT /access/scim/{provider}` | Liga ou muda: `{enabled, claim, maxBlocksPerHour, maxLeavesPerHour}`. Sem `claim`, vale `sub`. Se o endereço do provedor mudou, apaga as pessoas, os grupos e os tokens do anterior |
| `POST /access/scim/{provider}/tokens` | Cria um token, com `expiresInDays` (até 730; 0 não vence). `secret` só aparece aqui; 409 se já há dois |
| `DELETE /access/scim/{provider}/tokens/{id}` | Revoga |
| `GET /access/people` | Pessoas. `managed` diz que o provedor a mandou por SCIM, e `blockedByProvider`, que foi ele que a bloqueou |
| `POST /access/people` | Cria uma conta com senha provisória |
| `PUT /access/people/{id}` | Papel (`admin`, `auditor` ou `dev`) e bloqueio; 409 se não sobrar nenhum administrador, ou ao liberar quem o provedor bloqueou por SCIM |
| `POST /access/people/{id}/password` | Gera outra senha provisória, encerra os logins, apaga os tokens de API e desfaz as contas de chat da pessoa |
| `GET /themes` | Temas instalados (administrador) |
| `POST /themes` | Instala |
| `PUT /themes/active` | Ativa; `id` vazio volta ao padrão |
| `GET /themes/{id}/theme.css` | CSS para a prévia |
| `DELETE /themes/{id}` | Apaga |
| `GET /network/hosts` | Destinos da internet liberados para as sandboxes (administrador); `source` é `installation` ou `admin` |
| `POST /network/hosts` | Libera o `host` (aceita URL e `*.dominio`) ou religa um da instalação |
| `DELETE /network/hosts/{host}` | Remove o liberado pelo administrador ou desliga um da instalação |
| `GET /network/blocks` | Domínios recusados nos últimos 7 dias que continuam fora da lista, e em que `blueprints`; nunca de quem |
| `GET /network/identity` | Se o proxy reconhece de que sandbox é o tráfego (administrador): `unknown`, `ok` ou `failing` |
| `GET /network/requests` | Pedidos de destinos: todos, para quem administra; os próprios, para as outras pessoas (sem token) |
| `POST /network/requests` | Pede um `host` para um `blueprintId` ou um `teamId`, com um `reason` de 10 a 500 caracteres (sem token). `sandboxId`, opcional, é a sandbox em que ele foi recusado. O nome completo de um destino da rede interna que só um curinga libera pode ser pedido se a rede já o recusou a uma sandbox da pessoa: o pedido sai com `internal`. Se o mesmo já foi pedido, devolve o que existe. 409: `network_host_available`, já está liberado; `network_outside_list`, a lista do blueprint o exclui e a pessoa não a edita; `network_requests_full`, 20 à espera |
| `DELETE /network/requests/{id}` | Retira um pedido próprio que ainda espera (sem token) |
| `POST /network/requests/{id}/approve` | Libera o destino só para o blueprint ou o time do pedido (administrador). `days` é 7, 30 ou 90, que é o padrão; `forever` é sem prazo; `note` vai a quem pediu. 409 `network_request_answered` se já foi respondido |
| `POST /network/requests/{id}/reject` | Recusa, com uma `note` opcional (administrador) |
| `GET /network/grants` | Destinos liberados por blueprint e por time (administrador) |
| `DELETE /network/grants/{blueprint}/{host}` | Encerra uma liberação; as conexões abertas caem em até 20 segundos |
| `GET /audit` | Auditoria (administrador e auditor) |
| `GET /audit/export` | A auditoria num arquivo, do registro mais antigo para o mais novo, com os mesmos filtros da lista (administrador e auditor; escopo `audit:export`). `format` é `jsonl` ou `csv`. Não aceita `_limit`, `_cursor`, `_sort` nem `_fields`. Uma falha no meio corta a conexão: o que terminou de baixar está completo. [Formato e carga periódica](../operations/auditoria.md) |
| `GET /retention` | Por quantos dias cada registro fica guardado, os padrões e os mínimos (administrador, sem token). 0 guarda sempre |
| `POST /retention/preview` | O que `auditDays`, `taskDays` e `usageDays` apagariam, sem salvar. `shortens` diz se algum prazo diminui (administrador, sem token) |
| `PUT /retention` | Troca os três prazos (administrador, sem token). Leva a `revision` lida; 409 `conflict` se alguém mudou antes. Um prazo menor exige `confirm: true` |
| `GET /usage` | [Uso](../operations/uso.md) de um período: pessoas ativas, sessões, tarefas, tempo ligada e recursos reservados. `scope` é `me` (padrão), `team` com `teamId` (maintainer do time, administrador e auditor) ou `organization` (administrador e auditor). `from` e `to` são dias incluídos, até 92, em `timeZone` (padrão `UTC`). Tempos em segundos; nenhum nome de pessoa. Com um [preço](../operations/orcamento.md) definido, traz `currency` e, em cada grupo e dia, `cost` em milionésimos da moeda |
| `GET /usage/export` | O mesmo em CSV, uma linha por time, com horas. Aceita os mesmos parâmetros. Com um preço definido, termina com as colunas `custo` e `moeda`. O de um time e o da organização ficam na auditoria |
| `GET /budgets` | Preço do recurso reservado (`price`) e, em `teams`, a verba (`amount`) e o gasto (`spent`) de cada time no mês (administrador e auditor). [Preço e orçamento](../operations/orcamento.md): os valores são inteiros em milionésimos da moeda. Sem preço, não há `spent`. `unknownResources` diz que o gasto real é maior |
| `PUT /budgets/price` | Troca `currency`, `cpuHour`, `gbHour` e `timeZone` (administrador). 409 `currency_change` se a moeda muda e há orçamentos: repita com `confirmCurrency: true`. Mudar o preço ou a moeda permite repetir os avisos do mês |
| `DELETE /budgets/price` | Remove o preço (administrador); os orçamentos ficam guardados |
| `GET /teams/{id}/budget` | Verba, gasto no mês e limite de ligadas do time (maintainer, administrador e auditor) |
| `PUT /teams/{id}/budget` | Troca o que vier no corpo (administrador): a verba mensal em `amount`, que exige um preço; `block`, se ela impede novas sandboxes; e `running`, o limite de ligadas ao mesmo tempo, em que `0` o tira |
| `DELETE /teams/{id}/budget` | Deixa o time sem orçamento (administrador); o limite de ligadas fica |

### Perfis e skills

`level` é `me` (o seu perfil), `organization` ou o id de um time. O que cada
nível faz está em [Perfis e skills](../operations/perfis-e-skills.md).

| Rota | O que faz |
|---|---|
| `GET /profiles/{level}` | Instruções, skills e playbooks (sem o conteúdo) e regras do perfil |
| `PUT /profiles/{level}/instructions` | Grava as instruções; `text` vazio as apaga. `version` é a que se editava (0 se não havia); se alguém salvou outra, responde 409 |
| `POST /profiles/{level}/skills` | Cria uma skill com `files`, o conteúdo por caminho |
| `POST /profiles/{level}/imports` | Lê um `.zip` ou `.tar.gz` (corpo binário, até 8 MB) e devolve `files`, sem gravar |
| `GET /playbooks` | Os [playbooks](../operations/playbooks.md) que você pode usar: os seus, os dos seus times e os da organização, com o conteúdo |
| `GET /playbook-examples` | Os exemplos que vêm com a plataforma; só existem num perfil depois de salvos |
| `POST /profiles/{level}/playbooks` | Cria um playbook com `name`, `text` e, se quiser, `description`, `fields`, `repoUrl`, `blueprint` e `agent`. Cada campo tem `key`, `label`, `type` (`text` ou `choice`, com `options`), `required` e `initial`, e aparece no texto como `{{key}}`. 422 se parece haver uma credencial |
| `PUT /profile-items/{id}/playbook` | Grava uma versão nova, com `playbook` e a `version` que se editava. Gatilhos e agendamentos continuam na deles |
| `POST /profile-items/{id}/render` | Preenche com `values` e devolve o pedido pronto em `text`, sem enviar. `version` pede uma versão guardada; `teamId`, as regras do time |
| `GET /profile-items/{id}/uses` | Os gatilhos e agendamentos que usam o playbook. `others` é quantos mais existem que você não pode ver |
| `GET /profile-items/{id}` | Instruções, skill ou playbook com o conteúdo; `version` mostra uma guardada |
| `PUT /profile-items/{id}` | Grava uma versão nova da skill |
| `PUT /profile-items/{id}/state` | `enabled` liga ou desliga; `required` impede que as pessoas a dispensem |
| `DELETE /profile-items/{id}` | Apaga, com as versões |
| `GET /profile-items/{id}/versions` | As últimas 20 versões, com autor, data e hash |
| `POST /profile-items/{id}/restore` | Volta à `version` guardada, que vira a mais nova |
| `PUT /profile-items/{id}/dismissed` | Dispensa, só para você, uma skill do time ou da organização |
| `GET /profiles/{level}/mcp-servers` | Servidores MCP do perfil, sem o valor dos cabeçalhos. `blocked` diz por que um deles não chega às sandboxes: `policy`, `network`, `secret`, `name` (a organização tem um com este nome) ou `team` (um time seu tem) |
| `POST /profiles/{level}/mcp-servers` | Cadastra `{name, description, url, headers, tools, enabled, unattended}`; `tools` vazia libera todas as ferramentas |
| `PUT /mcp-servers/{id}` | Altera a partir da `version` lida; se já há outra, responde 409. Um cabeçalho sem `value` fica com o que já tinha, desde que o endereço continue no mesmo servidor. Sem `auth`, `clientId`, `clientSecret` ou `scopes`, fica o que já estava |
| `DELETE /mcp-servers/{id}` | Apaga, com os cabeçalhos |
| `POST /mcp-servers/{id}/test` | Pergunta ao servidor que ferramentas ele tem; `reason` diz por que ele não respondeu, sem repetir a resposta |
| `PUT /mcp-servers/{id}/issuer` | Aprova o endereço de login que o teste mostrou (`{issuer, host, resource}`, com `resource` só se ele veio), num servidor com `auth` igual a `oauth`; se ele já indica outro, responde 409 |
| `POST /mcp-servers/{id}/login` | Começa a conectar a sua conta: responde `{url, host, issuer, scopes}`. A volta é por `/api/auth/mcp/{id}`, que leva a `/?mcp_login=<id>` ou `/?mcp_login_error=<motivo>` |
| `GET /mcp-authorizations/{id}` | Como essa autorização terminou, só para a sessão que a começou |
| `PATCH /mcp-servers/{id}/login` | Escolhe se as tarefas sem ninguém por perto usam a sua conexão (`{unattended}`) |
| `DELETE /mcp-servers/{id}/login` | Desfaz a sua conexão; `revocation` diz o que houve no servidor de login (`revoked`, `failed` ou `manual`) |
| `GET /mcp-logins` | As suas conexões, também as de servidores que você não recebe mais |
| `GET /profile-preview` | O que o agente de uma sandbox nova receberia, com `teamId` e `blueprint` |
| `GET /profile-policy` | Regras da organização para os perfis |
| `PUT /profile-policy` | Altera (administrador). Todas as regras são obrigatórias, inclusive as dos playbooks (`personalPlaybooks`, `maxPlaybooks`) e as dos servidores MCP (`personalMcp`, `maxMcpServers`, `maxMcpKb`, `mcpSeconds`, `mcpLogins`) |
| `GET /teams/{id}/profile-policy` | O que o time restringe |
| `PUT /teams/{id}/profile-policy` | Altera (administrador) |
| `GET /sandboxes/{id}/profile` | O que a sandbox recebeu e se há perfil novo (`outdated`) |
| `POST /sandboxes/{id}/profile` | Aplica o perfil de agora na sandbox ligada; vale para as sessões abertas depois |

## Para criar uma lista

1. Declare os filtros e a ordenação em `internal/controlplane/api/lists.go`.
2. Se a coleção é pequena, responda com `writeList`. Se cresce sem limite, use
   `writePage` e declare as colunas em `pgstore/page.go`, com um índice por data
   e ID.
3. Acrescente a rota e os filtros nesta página. `TestDocumentacaoCobreAsRotas`
   falha se a rota ficar de fora.

## Listas de repositórios

A organização, cada time e cada conta de código têm uma lista dos repositórios em que os agentes podem trabalhar, e o repositório precisa passar nas três. O formato é um só:

```json
{ "all": false, "only": ["gitlab.example.com/acme", "github.com/acme/api"] }
```

- Os dois campos são obrigatórios: sem um deles, a resposta é 422, para um pedido incompleto não abrir uma lista fechada.
- Para trocar uma lista (`PUT` e `PATCH`), mande junto, em `previous`, a que você leu. Se ela já não é a que vale, a resposta é 409 `conflict` e nada muda. Ao conectar uma conta e nas rotas de impacto, `previous` não existe.
- `all: true` libera todos, com `only` vazio. `all: false` com `only` vazio não libera nenhum.
- Cada entrada é `servidor/caminho` (ou a URL `https://`) de um repositório ou de um grupo, até 200 por lista. Na lista de uma conta, o servidor pode faltar, e só o dela é lido como servidor. Nas outras, um servidor sem ponto no nome leva `https://`, e volta assim.
- As rotas das listas e da busca não aceitam token de API.

O que muda para quem usa: [repositórios liberados](../operations/repositorios.md).
