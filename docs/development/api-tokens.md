# Tokens de API

Um token de API deixa um script, um job de CI ou outra ferramenta usar a [API
REST](api-rest.md) sem navegador. Ele é pessoal: age como você, com as suas
permissões **no momento de cada pedido**, reduzidas ao que você escolher ao
criá-lo. Se você perde um papel ou sai de um time, o token perde junto.

A lista de rotas, com os campos e o escopo de cada uma, está em
[`docs/api/openapi.json`](../api/openapi.json) (OpenAPI 3.1). A instalação serve
a versão dela em `GET /api/v1/openapi.json`.

## Antes de começar

1. Os tokens nascem **desligados**. Um administrador os liga em **Configurações →
   Acesso → Tokens de API** e escolhe a validade máxima (90 dias, até 365).
2. Em **Configurações → Tokens de API**, crie um com nome, validade (30 dias, se
   você não mudar) e o que ele pode fazer. O valor começa com `rat_` e aparece
   **uma vez**.
3. Guarde-o onde a sua ferramenta guarda segredos. Nunca no repositório.

```sh
export RA_URL=https://agentes.example.com
export RA_TOKEN=rat_...
```

## Do começo ao fim

Os passos criam uma sandbox, acompanham o agente, abrem um MR e apagam tudo. O
token precisa do escopo `sandboxes:write`, e você, de uma conta de código conectada
em **Configurações → Contas de código**. Eles usam `bash`, `curl` 7.76 ou mais
novo e `jq`, e os testes de ponta a ponta executam estes mesmos comandos.

Uma função evita repetir o endereço. O token vai por um arquivo temporário do
bash, e não como argumento, para não aparecer na lista de processos da máquina:

```bash
api() {
  curl --silent --show-error --fail-with-body \
    --config <(printf 'header = "Authorization: Bearer %s"\n' "$RA_TOKEN") \
    --header 'Content-Type: application/json' \
    --request "$1" "$RA_URL/api/v1$2" "${@:3}"
}
```

Crie a sandbox. A resposta vem antes de ela ficar pronta:

```bash
sandbox=$(api POST /sandboxes --data '{
  "blueprint": "linux-claude",
  "title": "Corrigir o login",
  "repoUrl": "https://git.example.com/acme/api.git"
}' | jq --raw-output .id)
echo "sandbox: $sandbox"
```

Espere ela conectar, por até cinco minutos:

```bash
for _ in $(seq 100); do
  estado=$(api GET "/sandboxes/$sandbox" | jq --raw-output '"\(.state) \(.connected)"')
  case $estado in
    "running true") break ;;
    failed*) echo "a sandbox falhou" >&2; exit 1 ;;
  esac
  sleep 3
done
[ "$estado" = "running true" ]
```

Abra uma sessão, que inicia o agente do blueprint:

```bash
api POST "/sandboxes/$sandbox/sessions" --data '{"name": "api"}'
```

Acompanhe o que ele faz: os vínculos e a atividade, e o que mudou no workspace.

```bash
api GET "/sandboxes/$sandbox?_expand=links,activity" | jq '{state, sessions, links, activity}'
api GET "/sandboxes/$sandbox/changes" | jq '{branch, commits, files}'
```

Abra o MR (ou PR) com a sua conta conectada. A branch de origem já precisa estar
no servidor de código:

```bash
api POST "/sandboxes/$sandbox/merge-requests" --data '{
  "sourceBranch": "corrigir-login",
  "targetBranch": "main",
  "title": "Corrigir o login"
}' | jq --raw-output .webUrl
```

Apague a sandbox. O workspace dela vai junto:

```bash
api DELETE "/sandboxes/$sandbox"
```

Pelo token não dá para escrever no terminal. Para dar uma tarefa pronta ao
agente, crie um agendamento (`schedules:write`) e use `POST /schedules/{id}/run`,
ou um gatilho.

## Escopos

O de escrita inclui a leitura do mesmo recurso. Não existe um escopo "tudo".

| Escopo | Libera |
|---|---|
| `sandboxes:read` | Ver as sandboxes, as sessões, os vínculos, a atividade e o que mudou no workspace. O fim da tela e o aviso de cada sessão (`preview` e `alert`) não vêm: pode haver um segredo neles |
| `sandboxes:write` | Ver também `preview` e `alert`; criar, renomear, suspender, retomar e apagar sandboxes; abrir e encerrar sessões; abrir MR e PR |
| `tasks:read` | Ver as tarefas dos gatilhos e agendamentos |
| `triggers:read`, `triggers:write` | Ver; criar, alterar e apagar gatilhos, e ver, tirar e confirmar o que espera [na fila](../operations/tarefas-em-espera.md) deles. O segredo do webhook só sai pela interface |
| `schedules:read`, `schedules:write` | Ver; criar, alterar, executar e apagar agendamentos |
| `blueprints:read`, `blueprints:write` | Ver; editar, duplicar e apagar blueprints. Salvar uma sandbox como blueprint pede também `sandboxes:write` |
| `memories:read`, `memories:write` | Ver; criar, editar e apagar notas, e ligar a memória |
| `profile:read`, `profile:write` | Ver; criar, editar e apagar as instruções, as skills e os [playbooks](../operations/playbooks.md) **do seu próprio perfil** |
| `audit:read` | Ler a auditoria, se você é administrador ou auditor |
| `audit:export` | [Exportar a auditoria](../operations/auditoria.md#exportar-um-arquivo) num arquivo, se você é administrador ou auditor. `audit:read` não o inclui, nem o contrário |
| `usage:read` | Ler o [uso](../operations/uso.md): o seu e, se você pode vê-los, o do time e o da organização, com o custo, o [preço e os orçamentos](../operations/orcamento.md). Inclui o custo das suas sandboxes |

**Nenhum token alcança**, seja qual for o escopo: o terminal, os anexos e o
preview; segredos, contas de código, senha e os próprios tokens; pessoas,
provedores de login, times e organização, inclusive os perfis deles; agentes homologados, limites, preço e
orçamentos (só a leitura), rede, temas e avisos; a aprovação do que um agente propôs para um blueprint.

Dê ao token só o que ele usa. `sandboxes:write`, `triggers:write`,
`schedules:write`, `blueprints:write` e `profile:write` fazem agentes rodarem com as suas contas e
variáveis: trate um token desses como a sua senha.

## Recusas

| Status | `code` | O que houve |
|---|---|---|
| 401 | `invalid_token` | O token não existe, venceu ou foi revogado, a organização desligou os tokens, a sua conta está bloqueada, com senha provisória ou sem o [segundo fator](../operations/segundo-fator.md) que a organização exige, ou faz tempo que você não entra na plataforma. A mensagem diz qual |
| 403 | `insufficient_scope` | Falta um escopo. A mensagem e o cabeçalho `WWW-Authenticate` dizem qual |
| 403 | `token_not_allowed` | A rota, ou o que se pediu nela, não é para tokens |
| 403 | `forbidden` | O token tem o escopo, mas você não tem a permissão |
| 404 | `not_found` | Não existe, ou você não o alcança |

- Com o cabeçalho `Authorization: Bearer rat_...`, o cookie de sessão é ignorado:
  um token recusado nunca cai na sessão do navegador.
- Se você entra por um provedor de login (SSO), o token só vale enquanto você
  entrar na plataforma de tempos em tempos: a cada 30 dias, ou o prazo da
  organização. Continuar conectado não conta. Parou por isso? Saia e entre de novo
  no navegador, e ele volta a valer.
- Pedidos com token não levam o `X-Requested-With`, que protege contra CSRF.
- A API não tem CORS: chame-a do seu servidor ou script, nunca de uma página.

## Se um token vazar

Revogue-o em **Configurações → Tokens de API**: ele deixa de valer no pedido
seguinte. Um administrador revoga o de qualquer pessoa em **Acesso**, ou desliga
todos de uma vez, sem apagá-los. Depois, filtre a auditoria pelo token
(`GET /audit?tokenId=tok-...`): toda ação feita com ele traz o nome e o ID dele.

**Revogar não desfaz o que ele criou.** Um gatilho ou agendamento continua
acionando agentes com as suas contas. Procure na auditoria do token:

- `trigger.create` e `schedule.create`: confira cada um e apague os que não são seus;
- `trigger.users`: veja em `allowedUsers` do gatilho quem mais pode acioná-lo;
- `schedule.update`, `trigger.instructions` e as outras mudanças: confira as
  instruções, o repositório e o blueprint;
- `sandbox.create` e `session.create`: apague as sandboxes que não são suas;
- `profile.personal_create` e `profile.personal_update`: reveja as suas instruções
  e skills em **Configurações → Perfis e skills**, porque todo agente seu as segue;
- `blueprint.update`: volte à versão anterior, porque ela vale para as próximas sandboxes.

O mesmo vale se a sua senha vazou. Quando um administrador a redefine, os seus
tokens são apagados, e as contas de chat ligadas, desfeitas; quando é você que a
troca, marque a opção de cortá-los.
