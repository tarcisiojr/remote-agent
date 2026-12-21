# API REST

Como a API do control plane é organizada e como escrever uma rota nova. Vale
para tudo em `/api/v1`. As rotas de login (`/api/auth`), de webhooks
(`/api/hooks`) e a API interna do Relay têm contratos próprios, mas usam o mesmo
formato de erro.

## Regras gerais

| Assunto | Padrão |
|---|---|
| Endereços | Substantivos no plural, em inglês, com hífen: `/blueprint-proposals`. Até dois níveis de recurso |
| Campos JSON | `camelCase`. IDs são texto com prefixo do tipo (`sbx-`, `trg-`, `tsk-`) e 128 bits sorteados (`NewID`): não são sequenciais nem dá para adivinhá-los. Trate-os como opacos, porque os antigos são mais curtos. O dono continua conferido em toda rota, e o que é de outra pessoa responde 404 |
| Datas | RFC 3339 em UTC: `2026-12-20T14:44:06Z` |
| Parâmetros de controle | Começam com `_`, para não se confundirem com os campos: `_limit`, `_cursor`, `_sort`, `_fields`, `_expand` |
| O que a API não conhece | É recusado com 400, na query e no corpo. Um nome digitado errado nunca é ignorado |
| Autenticação | Cookie de sessão. Toda requisição que altera estado leva `X-Requested-With` (proteção contra CSRF) |

### Métodos e status

| Método | Uso | Resposta |
|---|---|---|
| `GET` | Ler | 200 |
| `POST` | Criar, ou executar uma ação (`/suspend`, `/run`, `/approve`) | 201 com o recurso; 202 quando continua em segundo plano |
| `PUT` | Substituir o recurso inteiro | 200 com o recurso, ou 204 |
| `PATCH` | Mudar só os campos enviados | 200 com o recurso, ou 204 |
| `DELETE` | Apagar, ou voltar ao padrão | 204; 202 quando continua em segundo plano |

Quem cria um recurso com endereço próprio recebe o cabeçalho `Location`.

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
| `/sandboxes` | `id`, `title`, `ownerId`, `blueprint`, `repoUrl`, `state`, `connected`, `createdAt`, `updatedAt` | `title`, `state`, `createdAt`, `updatedAt` |
| `/tasks` | `state`, `sandboxId`, `triggerId`, `project`, `title`, `createdAt` | `createdAt` |
| `/audit` | `actorId`, `actor`, `action`, `target`, `at` | `at` |
| `/blueprints` | `id`, `name`, `source`, `docker`, `private`, `repo`, `createdAt` | `name`, `createdAt` |
| `/blueprint-proposals` | `sandboxId`, `blueprintId`, `createdAt` | `createdAt` |
| `/triggers` | `provider`, `repoUrl`, `blueprint`, `createdAt` | `createdAt` |
| `/schedules` | `name`, `repoUrl`, `blueprint`, `paused`, `nextRunAt` | `name`, `nextRunAt` |
| `/memories` | `repo`, `title`, `byAgent`, `createdAt`, `updatedAt` | `title`, `createdAt`, `updatedAt` |
| `/secrets` | `name` | `name` |
| `/themes` | `name`, `active`, `createdAt` | `name`, `createdAt` |
| `/access/people` | `name`, `email`, `role`, `origin`, `disabled`, `createdAt` | `name`, `email`, `createdAt` |
| `/access/providers` | `name`, `kind`, `enabled` | `name` |
| `/network/hosts` | `host`, `allowed`, `source`, `acceptsUploads`, `createdAt` | `host`, `createdAt` |
| `/network/blocks` | `host`, `count`, `lastAt` | `host`, `count`, `lastAt` |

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
| 401 | `unauthenticated`, `wrong_password` | Falta login |
| 403 | `forbidden`, `csrf`, `origin`, `password_change_required` | Sem permissão |
| 404 | `not_found` | Não existe, ou é de outra pessoa |
| 409 | `conflict`, `invalid_state`, `not_running` | O estado atual não permite |
| 412 | `gitlab_not_connected`, `github_not_connected`, `scm_not_connected` | Falta conectar uma conta |
| 413 | `too_large` | Corpo ou arquivo grande demais |
| 422 | `validation_failed`, `invalid_theme`, `provider_unreachable`, `gitlab_rejected`, `github_rejected` | O pedido foi entendido, mas um valor não serve |
| 429 | `too_many_attempts` | Tentativas demais |
| 500 | `internal` | Falha da plataforma, sem detalhes |
| 502 | `secrets_unavailable`, `agent_error` | O cofre, o servidor de código ou a sandbox não respondeu |

Toda resposta traz `X-Request-Id`. Quem chama pode enviar o próprio, em formato
UUID. O mesmo número aparece nos registros do control plane quando há erro 500.

## Rotas

Endereços relativos a `/api/v1`.

| Rota | O que faz |
|---|---|
| `GET /me` | Quem está logado |
| `PUT /me/password` | Troca a própria senha |
| `GET /sandboxes` | Lista |
| `POST /sandboxes` | Cria (202) |
| `GET /sandboxes/{id}` | Detalhe; aceita `_expand` |
| `PATCH /sandboxes/{id}` | Muda o `title`; vazio devolve a escolha ao agente |
| `DELETE /sandboxes/{id}` | Apaga (202) |
| `POST /sandboxes/{id}/suspend` | Suspende (202) |
| `POST /sandboxes/{id}/resume` | Retoma (202) |
| `GET /sandboxes/{id}/changes` | O que mudou no workspace da sandbox ligada: `{repo, branch, base, commits, files, truncated, activity}`. `base` é a branch padrão do remoto (vazia: só o que não foi commitado); `files` traz `status` (`added`, `modified`, `deleted`, `renamed`, `untracked`), `added` e `removed`; `activity` é o diário do agente (instruções, arquivos editados, comandos, ferramentas da plataforma, fim do turno), do Claude Code e dos launchers dele. Com `?path=`, o diff do arquivo: `{path, patch, binary, truncated}` (404 se o arquivo não mudou; 409 com a sandbox desligada) |
| `POST /sandboxes/{id}/blueprints` | Salva o workspace como blueprint |
| `POST /sandboxes/{id}/sessions` | Abre uma sessão; `agent` escolhe um agente homologado (vazio: o do blueprint ou o padrão) |
| `DELETE /sandboxes/{id}/sessions/{name}` | Encerra a sessão |
| `GET /sandboxes/{id}/sessions/{name}/terminal` | Terminal (WebSocket) |
| `POST /sandboxes/{id}/uploads` | Envia um anexo; `?name=` é o nome do arquivo |
| `POST /sandboxes/{id}/merge-requests` | Abre um MR ou PR |
| `POST /sandboxes/{id}/previews` | Link de um minuto que abre a `port` da sandbox no navegador (só o dono; ADR 0010) |
| `GET /sandboxes/{id}/previews/{port}` | Entrada do endereço fixo de uma porta: o preview manda para cá quem chega sem o cookie dele. Confere a sessão e o dono e redireciona ao link de um minuto; sem sessão, vai para a tela de entrada. Responde páginas, porque é o navegador que abre |
| `GET /blueprints` | Lista |
| `GET /blueprints/{id}` | Detalhe, com versões |
| `PUT /blueprints/{id}` | Salva uma versão (202: a imagem é construída depois) |
| `DELETE /blueprints/{id}` | Apaga |
| `POST /blueprints/{id}/duplicate` | Duplica |
| `DELETE /blueprints/{id}/versions` | Volta ao original |
| `GET /blueprint-proposals` | Propostas dos agentes |
| `POST /blueprint-proposals/{id}/approve` | Aprova |
| `DELETE /blueprint-proposals/{id}` | Recusa |
| `GET /tasks` | Tarefas abertas por gatilhos e agendamentos |
| `GET /triggers` | Lista |
| `POST /triggers` | Cria; a resposta traz o segredo. `agent` escolhe um agente homologado para as tarefas (vazio, o do ambiente) |
| `PATCH /triggers/{id}` | Muda `allowedUsers`, `instructions`, `listen`, `mention`, `agent` e `warm` (sandboxes de reserva, de 0 a 2: ficam clonadas, preparadas e desligadas à espera das tarefas; cada uma conta no limite de sandboxes do dono e não aparece na lista) |
| `GET /triggers/{id}/webhook` | Endereço e segredo, só para o dono |
| `DELETE /triggers/{id}` | Apaga |
| `GET /schedules` | Tarefas agendadas |
| `POST /schedules` | Cria; aceita `agent`, como os gatilhos |
| `PUT /schedules/{id}` | Altera, pausa ou retoma |
| `POST /schedules/{id}/run` | Executa agora (202) |
| `DELETE /schedules/{id}` | Apaga |
| `GET /memories` | Notas, sem o conteúdo |
| `POST /memories` | Cria |
| `GET /memories/{id}` | Nota completa |
| `PUT /memories/{id}` | Altera |
| `DELETE /memories/{id}` | Apaga |
| `GET /memory-settings` | Se os agentes usam a memória |
| `PUT /memory-settings` | Liga ou desliga |
| `GET /secrets` | Nomes dos segredos, nunca os valores |
| `PUT /secrets/{name}` | Grava |
| `DELETE /secrets/{name}` | Apaga |
| `GET /notifications` | Onde a pessoa recebe os avisos (`{googleChat: bool}`); o webhook não volta |
| `PUT /notifications/google-chat` | Liga os avisos num espaço do Google Chat (`{url}`, só `https://chat.googleapis.com/v1/spaces/.../messages`). Manda uma mensagem de boas-vindas e só guarda o webhook, no cofre, se o espaço aceitar (422 se recusar) |
| `DELETE /notifications/google-chat` | Desliga os avisos |
| `GET`, `PUT`, `DELETE` `/integrations/gitlab` e `/integrations/github` | Conta conectada |
| `GET /integrations/{gitlab,github}/permissions` | Confere ao vivo o que o token permite (`{kind, permissions: [{key, state, detail}]}`, com `state` `granted`, `missing` ou `unknown`). Num token fine-grained do GitHub, sonda os repositórios das automações da pessoa com pedidos incompletos, que não criam nada |
| `GET /limits` | Tempos e limites (administrador) |
| `PUT /limits` | Altera |
| `DELETE /limits` | Volta ao padrão |
| `GET /agents` | Agentes que a plataforma conhece, com os homologados e o padrão marcados (todos veem, para escolher na sessão) |
| `PUT /agents` | Homologa: `enabled` (ids) e `default` (administrador) |
| `DELETE /agents` | Volta aos da instalação: os que vêm com a plataforma, com o Claude Code como padrão |
| `POST /agents/custom` | Cadastra um agente (administrador): `id`, `name`, `args` (executável e opções), `base`, `prompt` (`argument`, `option` com `promptFlag`, `none`), `hosts`, `env`, `install`, `installHosts` (destinos só da instalação), `login` (comando de login, com o mesmo executável) e `stateEnv` (variável da pasta de estado). Nasce fora da homologação. Com `login`, a lista de agentes ganha a entrada `<id>-login` (`loginOf` diz de quem é), que acompanha a homologação do agente e não é alterada nem homologada sozinha. Com `install`, a instalação roda em segundo plano: `build` vai de `building` a `ready` ou `failed`, com o fim da saída em `buildLog` (só para o administrador); só depois de `ready` o agente pode ser homologado |
| `PUT /agents/custom/{id}` | Altera um agente cadastrado; passos novos, ou salvar depois de uma falha, reinstalam. Recusa com 409 durante uma instalação |
| `DELETE /agents/custom/{id}` | Apaga um agente cadastrado e o tira da homologação; o padrão não sai |
| `GET /access` | Como se entra na plataforma (administrador) |
| `PATCH /access` | Liga ou desliga o login com senha (`local`) |
| `GET /access/providers` | Provedores de login |
| `POST /access/providers` | Cadastra |
| `PUT /access/providers/{id}` | Altera |
| `DELETE /access/providers/{id}` | Remove |
| `GET /access/people` | Pessoas |
| `POST /access/people` | Cria uma conta com senha provisória |
| `PUT /access/people/{id}` | Papel e bloqueio |
| `POST /access/people/{id}/password` | Gera outra senha provisória |
| `GET /themes` | Temas instalados (administrador) |
| `POST /themes` | Instala |
| `PUT /themes/active` | Ativa; `id` vazio volta ao padrão |
| `GET /themes/{id}/theme.css` | CSS para a prévia |
| `DELETE /themes/{id}` | Apaga |
| `GET /network/hosts` | Destinos da internet liberados para as sandboxes (administrador); `source` é `installation` ou `admin` |
| `POST /network/hosts` | Libera o `host` (aceita URL e `*.dominio`) ou religa um da instalação |
| `DELETE /network/hosts/{host}` | Remove o liberado pelo administrador ou desliga um da instalação |
| `GET /network/blocks` | Domínios recusados nos últimos 7 dias que continuam fora da lista |
| `GET /audit` | Auditoria (administrador) |

## Para criar uma lista

1. Declare os filtros e a ordenação em `internal/controlplane/api/lists.go`.
2. Se a coleção é pequena, responda com `writeList`. Se cresce sem limite, use
   `writePage` e declare as colunas em `pgstore/page.go`, com um índice por data
   e ID.
3. Acrescente a rota e os filtros nesta página. `TestDocumentacaoCobreAsRotas`
   falha se a rota ficar de fora.
