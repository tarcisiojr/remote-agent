# Organização do código

Onde fica cada coisa e de que lado colocar o que é novo.

## Processos

Cada processo tem um `cmd/` que só lê a configuração e monta as partes.

| Processo | Pacote | Papel |
|---|---|---|
| `controlplane` | `internal/controlplane` | Domínio, API e persistência |
| `relay` | `internal/relay` | Liga o navegador e o control plane às sandboxes |
| `agentd` | `internal/agentd` | Roda dentro da sandbox |
| `egress` | `internal/egress` | Proxy de saída |
| `ra-editor` | `internal/editorcli` | Roda na máquina da pessoa e liga o editor dela à sandbox |

Um processo não importa o pacote de outro. O que eles compartilham fica em pacotes neutros: `protocol` (mensagens e caminhos), `claudecode` (linha de comando e variáveis do Claude Code), `agenttoken`, `tlsconf`, `netguard` (que endereços de rede são da internet, internos ou proibidos), `ids`, `logging` (registros e número do pedido), `httpwatch` (acompanha os pedidos HTTP), `standby` (a vez da réplica ativa; `standby/remote` a leva ao Relay) e `metrics`.

Só `metrics` conhece a biblioteca do Prometheus. No control plane, `telemetry` mede por fora, com decoradores do cofre, do provider, do banco e dos servidores de código; o que só o domínio sabe chega pela interface `Meter`. Métrica nova declara os valores de cada rótulo e ganha uma linha em [observabilidade](../operations/observabilidade.md), que um teste cobra.

## Control plane

```mermaid
flowchart TB
    main[cmd/controlplane] --> api
    api[api<br/>HTTP e ferramentas MCP] --> automation & blueprints & connections & memory & profiles & mcpservers & access & scim & teams & sharing & recordings & editor & splits & tokens & themes & webhooks & chat & cp
    automation & splits --> blueprints
    teams --> policyfile --> cp
    automation & blueprints & connections & memory & profiles & mcpservers & access & scim & teams & sharing & recordings & editor & splits & tokens & themes & webhooks & chat --> cp
    mcpservers --> mcpauth
    mcpauth & mcpservers & webhooks & chat --> outbound
    cp[controlplane<br/>domínio comum e ciclo de vida das sandboxes] --> scm & provider
    pgstore & relayclient & secrets --> cp
    gitlab & github --> scm
    slack & googlechat --> chat
```

As dependências seguem as setas, nunca o contrário. `controlplane` não conhece os pacotes de cima.

| Pacote | Cuida de |
|---|---|
| `controlplane` | Tipos, erros, autorização (`authz.go`), escolha da conta de código (`connections.go`), máquina de estados, sandboxes, vínculos, limites e auditoria |
| `authorship` | O texto que identifica o agente em commits, MRs e comentários. Só compõe: não conhece o domínio |
| `gitpush` | O que um `git push` muda, lido do começo do pedido |
| `access` | Contas, senhas, segundo fator, provedores de login, os grupos deles e sessões do navegador |
| `scim` | O SCIM 2.0 dos provedores de login: configuração, tokens, pessoas, grupos e o protocolo. Quem decide o bloqueio e o que cada grupo dá é `controlplane` (`directory.go` e `directorygroups.go`), junto com o banco; quem põe e tira dos times é `access`, chamado pela montagem |
| `teams` | Organização, times e membros |
| `policyfile` | As regras de segurança num arquivo: leitura, comparação e os perfis prontos |
| `sharing` | Convites para acompanhar uma sessão: quem recebe, quando acabam e quem está vendo. Também as sugestões que o dono aceita, o controle que ele dá e os trabalhos passados adiante |
| `recordings` | As gravações de sessões: começar e parar, o que se apaga e se retira da tela, a cifra, os limites, o prazo e a leitura. O aviso a quem acompanha é de `sharing`, ligado pela montagem; quais segredos apagar, de `controlplane` (`KnownSecrets`) |
| `editor` | O editor da máquina da pessoa: o código, a credencial, as conexões e quando acabam (ADR 0065) |
| `tokens` | Tokens de API e as regras deles |
| `webhooks` | Webhooks de saída: quem cria, a assinatura, a conferência do destino e a entrega. Quem põe os eventos na fila é o store |
| `chat` | A [conversa pelo chat](../operations/conversa-pelo-chat.md): canais, contas ligadas, fios, comandos e entregas. Não conhece nenhum serviço |
| `slack`, `googlechat` | Um serviço de chat cada: a assinatura, a leitura dos pedidos e o envio |
| `connections` | Contas de código, da pessoa e do time: conectar por token ou pela aplicação do servidor, renovar e revogar o acesso, apagar, onde são usadas e a importação do formato antigo |
| `variables` | Variáveis de um time e as da pessoa num repositório: guardar, trocar e apagar. Quais uma sandbox recebe é de `controlplane` (`variables.go`) |
| `automation` | Gatilhos, webhooks, tarefas, agendamentos e comentários |
| `splits` | As [tarefas divididas](../operations/tarefas-divididas.md): a divisão, a confirmação, a rotina que leva as partes e a etapa final. O estado, os branches de cada parte e as vagas são de `controlplane` (`splits.go`) |
| `recurrence` | A periodicidade que uma pessoa escolhe (cron e fuso), dos agendamentos e da manutenção dos blueprints |
| `blueprints` | Catálogo, versões, imagens e propostas |
| `images` | Verificação, assinatura e exceções das imagens; o que está em uso e a limpeza do que não está |
| `memory` | Notas dos agentes |
| `profiles` | Perfis, skills e playbooks: gravação e versões, importação, composição e entrega às sandboxes, e os exemplos de playbook. O formato e o preenchimento deles são de `controlplane` (`playbook.go`) |
| `mcpservers` | Servidores MCP do cadastro: quem cuida, o teste, e os pedidos dos agentes, que a plataforma leva com a credencial |
| `mcpauth` | A conversa com os servidores de login dos servidores MCP: descoberta, cadastro, troca, renovação e revogação dos tokens. Só o protocolo: quem pode, o cofre e a auditoria são de `mcpservers` |
| `outbound` | A trava de destino dos pedidos que saem da plataforma para endereços que uma pessoa escreveu: webhooks e servidores MCP |
| `themes` | Temas da empresa |
| `auth` | Conversa com os provedores de login (OpenID Connect) |
| `scm`, `gitlab`, `github` | Servidores de código |
| `provider` | Onde as sandboxes rodam (Docker ou Kubernetes) |
| `pgstore`, `memstore` | Persistência: Postgres e memória, para testes |
| `api` | Traduz HTTP e MCP em chamadas ao domínio |

### Regras

- **Regra de negócio não fica em `api`.** O handler lê o pedido, chama o domínio e traduz o resultado. Erros de domínio viram status em `writeDomainError`.
- **Só `authz.go` decide quem pode o quê.** Pergunte com `Can` ou `Authorize`, e filtre consultas com `ReachOf`; nunca compare papel ou dono. Uma ação nova entra na tabela `rules` e na matriz de `authz_test.go`. O que um token de API alcança está em `scopes.go`: ação que não está lá é negada a ele.
- **Cada serviço declara a persistência que usa.** As interfaces de `store.go` são divididas por assunto; componha só as necessárias. `cp.Store` inteiro é só para quem monta a aplicação.
- **Quem muda o estado confere o estado.** `UpdateSandbox` recebe o estado de partida e devolve `ErrConflict` se ele mudou. Limites são conferidos na mesma transação que cria o registro.
- **Quem muda o estado, o time ou os recursos de uma sandbox acerta o uso** na mesma transação, com `syncRun` (`pgstore/usage.go`, e o equivalente no `memstore`). `storetest/usage.go` compara os trechos abertos com as sandboxes ligadas ([ADR 0024](../adr/0024-medir-o-uso.md)).
- **Trabalho em segundo plano usa `Background`**, que dá prazo e permite esperar no desligamento. O que um reinício interrompe precisa de um `Reconcile`.

### Como acrescentar

| O que | Onde |
|---|---|
| Servidor de código | Um pacote que devolva `scm.Provider` e uma linha no registro de `cmd/controlplane`. Na interface, `web/src/lib/scm.ts` e `web/src/features/settings/connections` |
| Serviço de chat | Um pacote que devolva `chat.Provider` e uma linha em `cmd/controlplane`. Na interface, `web/src/lib/chat.ts` |
| Operação no banco | A interface do assunto em `store.go`, `pgstore`, `memstore`, `storetest` (a suíte roda nos dois) e, para simular falhas, `storetest/faulty.go` |
| Tabela ou coluna | Uma [migração](#migrações-do-banco) nova |
| Evento de webhook | Em `events.go`: o nome, o tipo do corpo e, se vier do banco, a função que o descobre comparando o antes e o depois; em `api/eventhooks.go`, o resumo; em [Webhooks](webhooks.md), uma linha; na interface, `web/src/lib/webhooks.ts`. Depois, `make openapi` |
| Rota na API | Uma linha em `s.routes`, que vira a especificação ([API REST](api-rest.md#quem-pode-o-quê)), e `make openapi` |
| Regra de segurança | O campo em `TeamPolicy`; em `rules.go`, o valor com a origem; em `rulechanges.go`, quando ele afrouxa. Os testes dos dois falham enquanto faltar. Se o padrão muda quem já usa, uma migração grava o valor antigo. Na interface, `web/src/lib/security.ts` e `web/src/features/settings/security`. Depois, a tabela do [guia](../operations/politicas-de-seguranca.md) Ela entra também nos perfis de `policyfile/profiles` e, com nome e efeito ao fechar, em `web/src/lib/policy-rules.ts`; os testes falham enquanto faltar |
| Lista na API | Ver [API REST](api-rest.md#para-criar-uma-lista) |
| Outro agente da plataforma | Um `adapter.Adapter` em `internal/adapter`, na lista `builtin` ([interface](../architecture/05-adaptadores-e-contexto.md#interface-no-código)). Se ele divide o login entre as sandboxes, `LoginFile` e `LoginAccount` dizem onde ler [de que conta é](../operations/login-dos-agentes.md) |

### Migrações do banco

Ficam em `internal/controlplane/pgstore/migrations`, embutidas no binário. O control plane aplica as que faltam ao iniciar, em ordem de nome e todas na mesma transação.

1. Crie `NNNN_assunto.sql` com o número seguinte ao da última da `main`. Se outra branch usar o mesmo número antes, renumere a sua.
2. Escreva só o caminho de ida, para um banco com dados: uma coluna obrigatória precisa de valor padrão. Comandos que não rodam em transação, como `CREATE INDEX CONCURRENTLY`, não servem.
3. Se ela transforma dados, teste com um banco populado na versão anterior, como em `teams_test.go`.

**Migração que já está na `main` não muda, não troca de nome e não some**: para corrigir, crie outra. O `make migrations-check` confere isso nos commits da branch, e o CI também. O control plane guarda o SHA-256 de cada uma em `schema_migrations` e [recusa o banco](../operations/versoes.md#quando-o-control-plane-recusa-o-banco) se o conteúdo mudou ou se não conhece alguma.

Isso vale também para o seu banco local: ele será recusado se você editar uma migração depois de aplicá-la, ou voltar para uma branch que não a tem. Enquanto ela muda, rode os testes do `pgstore`, que criam um banco para cada teste, e só suba a plataforma quando ela estiver pronta.

### Limite conhecido

**Só uma réplica** do control plane e uma do Relay trabalham por vez. O Relay guarda as conexões em memória, e as travas por tarefa da automação também. A segunda réplica de cada um só espera ([ADR 0058](../adr/0058-reserva-do-control-plane.md) e [0062](../adr/0062-reserva-do-relay.md)), e `internal/standby` garante isso. O que ele pede do código novo:

- Um cliente HTTP parte de `http.DefaultTransport`, que confere o prazo da vez. Um transporte próprio usa o `DialContext` dele ou ganha um `WrapDial`, chamado em `cmd/controlplane`.
- O banco só é aberto por `pgstore.Open` ou `OpenActive`: uma conexão por fora escaparia da barreira.
- Trabalho novo começa depois de `waitTurn`, e o que uma queda interrompe precisa de um `Reconcile`.
- No Relay, estado que precise sobreviver à troca vai para quem assume junto com a vez, como os acessos cortados (`internal/standby/remote`). O resto as sandboxes trazem de novo ao reconectar.

## Testes

- `cptest` monta o control plane em memória, com provider, Relay e servidor de código simulados. Use-o nos testes do domínio.
- Os testes do `pgstore` só rodam com `RA_TEST_DATABASE_URL`. O `make go-check` a define quando o ambiente local existe, e o CI sempre.
- O `TestDockerReal`, do `provider`, confere no Docker de verdade o que o servidor simulado supõe. Só roda com `RA_TEST_DOCKER_SOCKET` (o caminho do socket) e `RA_TEST_DOCKER_IMAGE` (uma imagem local com `sh`), e usa recursos de nome próprio.
- **Um teste não disputa corrida com o relógio.** A máquina ocupada demora: não fixe "agora" antes de preparar os dados, nem exija que algo termine em poucos milissegundos. Sem rede de verdade, use `testing/synctest`, em que o tempo só anda quando ninguém tem o que fazer; com ela, espere pelo resultado, com um limite folgado. O que continua em segundo plano precisa acabar antes do teste.
- Um teste que varia é um defeito, dele ou do produto: veja [Testes instáveis](testes-instaveis.md). O `internal/testrules` recusa dois padrões que já nos pegaram.
- Um segredo falso procurado num texto não pode caber num id sorteado (`[a-z2-7]`): use maiúscula, hífen ou outro sinal.
- O `make go-check` reprova se a cobertura do Go de produção ficar abaixo de `GO_COVERAGE_MIN` (95%). Contam as linhas que qualquer pacote de teste executa; os auxiliares (`cptest`, `storetest`, `authtest`) ficam fora, e `cmd/` também: ali só há leitura de configuração e montagem dos serviços, que o `make e2e` exercita. Regra que nascer em `cmd/`, como uma validação, ganha teste no próprio pacote. Sem o Postgres, ele só avisa.
- O caminho completo, da interface ao terminal, é testado pelo `make e2e`: veja [Testes e2e](testes-e2e.md). Mudança visível a quem usa ganha um cenário.

## Interface web

`web/src/features` tem uma pasta por área da tela, e `web/src/lib`, a lógica sem tela. O que é da tela não sabe de HTTP: tudo passa por `api` (`lib/api`), que também tem a versão de demonstração.

- Chaves do cache de consultas: `lib/query-keys.ts`.
- Falha de uma ação: `toastError`, em `lib/toast-error.ts`.
- Tela grande vira uma pasta, como `features/settings/automation`.
