# 02 — Componentes

## Zonas de rede

A segurança começa na topologia. São quatro zonas, e cada uma só fala com a vizinha.

```mermaid
flowchart TB
    subgraph ACESSO[Zona de acesso]
        browser[Navegador]
        ztna[ZTNA / Reverse proxy<br/>TLS + WAF]
        sso[SSO + MFA]
    end

    subgraph CONTROLE[Zona de controle — cluster control]
        ui[Web UI]
        bff[BFF / API Gateway]
        svc[Serviços de domínio]
        relay[Relay Gateway]
        data[(Postgres · NATS · MinIO · OpenBao)]
    end

    subgraph EXEC[Zona de execução — cluster exec, VLAN isolada]
        sbx1[Sandbox Linux<br/>Kata]
        sbx2[Sandbox Windows<br/>KubeVirt]
        sbx3[Sandbox macOS<br/>Orchard]
    end

    subgraph EGRESS[Zona de egress]
        proxy[Egress Proxy<br/>allowlist + Credential Injector]
    end

    ext[LLM APIs · GitLab/GitHub · Mirror de pacotes]

    browser --> ztna --> bff
    ztna -.-> sso
    bff --> ui
    bff --> svc --> data
    bff <--> relay
    sbx1 & sbx2 & sbx3 ==>|TLS, saída| relay
    sbx1 & sbx2 & sbx3 -->|todo tráfego externo| proxy --> ext
```

**Regras de rede**

- A sandbox alcança **somente** o Relay e o Egress Proxy. O proxy pergunta ao control plane de que sandbox é cada endereço, para aplicar a lista do blueprint dela.
- O control plane nunca abre conexão para dentro da sandbox. Quem conecta é o `agentd`, de dentro para fora.
- A sandbox não alcança Postgres, OpenBao, a API administrativa nem a rede corporativa.
- Endpoint de metadados de nuvem (`169.254.169.254`) bloqueado nas sandboxes.

## Control plane

> A tabela descreve a arquitetura-alvo. No código, quase tudo é um processo só, o `controlplane`, dividido em pacotes: veja [Organização do código](../development/organizacao-do-codigo.md).
>
> **Ainda não existem:** warm pools genéricos (há as reservas por gatilho, abaixo), os providers KubeVirt e Orchard, o Adapter Registry como serviço (os adaptadores do Claude Code e do OpenCode estão em `internal/adapter`), os Channel Connectors, NATS e MinIO.

| Componente | Responsabilidade |
|---|---|
| **Web UI** | Sessões, timeline do agente, terminal, diff, preview de portas, MRs, administração |
| **BFF / API Gateway** | Valida OIDC e RBAC, expõe REST e WebSocket para a UI, rate limit |
| **Session Service** | Máquina de estados da sessão, fila, quotas, suspensão por ociosidade |
| **Provisioner** | Traduz "workspace do blueprint X" em chamadas ao `ComputeProvider` certo; mantém warm pools |
| **Compute Providers** | `K8sSandboxProvider`, `KubeVirtProvider`, `OrchardProvider` (detalhes abaixo) |
| **Blueprint Service** | Catálogo versionado de blueprints ([06 — Blueprints](06-blueprints.md)) |
| **Image Builder** | Constrói as imagens dos blueprints e dos agentes, refaz as dos blueprints que pedem ([ADR 0030](../adr/0030-manutencao-dos-blueprints.md)), assina com a chave da instalação e verifica com o Trivy num contêiner isolado ([ADR 0026](../adr/0026-verificacao-e-assinatura-das-imagens.md)); Packer é planejado |
| **Adapter Registry** | Catálogo de adaptadores de client ([05 — Adaptadores](05-adaptadores-e-contexto.md)) |
| **Context Composer** | Monta as camadas de contexto e gera os arquivos no formato de cada client |
| **Platform MCP** | MCP server que o agente usa para falar com a plataforma |
| **Secrets Service** | Escopos de secrets sobre o OpenBao; entrega por env, arquivo ou proxy |
| **Credential Broker** | Emite tokens de curta duração para GitLab/GitHub |
| **SCM Connectors** | GitHub App e integração GitLab: clone, branch, MR/PR, comentários, pipelines |
| **Webhook Ingress** | Recebe webhooks, verifica assinatura, normaliza o evento |
| **Trigger Engine** | Avalia regras (fonte, filtro, ação) e cria ou retoma sessões |
| **Channel Connectors** | [Conversa com as sessões pelo chat](../operations/conversa-pelo-chat.md): Slack e Google Chat, um adaptador cada. Conferem a assinatura, levam a mensagem da pessoa ao agente e a resposta dele ao fio |
| **Theme Service** | Instala, valida, versiona e serve temas ([07 — Frontend e temas](07-frontend-e-temas.md)) |
| **Relay Gateway** | Termina o TLS dos `agentd` e confere o token de cada um; multiplexa PTY, eventos e chamadas MCP |
| **Audit Service** | Registro imutável de ações, gravações de sessão, exportação para o SIEM |

### Interface `ComputeProvider`

Contrato que isola o resto da plataforma do tipo de infraestrutura. A interface em uso é `provider.Provider` (`internal/controlplane/provider`), com as implementações Docker e Kubernetes. Este é o esboço do alvo (Go):

```go
// ComputeProvider cria e controla sandboxes num tipo de infraestrutura.
type ComputeProvider interface {
    Name() string
    Capabilities() ProviderCapabilities // SOs, suspensão, snapshot, warm pool

    Create(ctx context.Context, spec SandboxSpec) (SandboxRef, error)
    Suspend(ctx context.Context, ref SandboxRef) error
    Resume(ctx context.Context, ref SandboxRef) error
    Destroy(ctx context.Context, ref SandboxRef) error
    Status(ctx context.Context, ref SandboxRef) (SandboxStatus, error)
}
```

| Provider | Base | SO | Observações |
|---|---|---|---|
| `K8sSandboxProvider` | `kubernetes-sigs/agent-sandbox` (`Sandbox`, `SandboxTemplate`, `SandboxClaim`, `SandboxWarmPool`) + RuntimeClass Kata | Linux | Primeiro provider. Warm pool nativo |
| `KubeVirtProvider` | KubeVirt `VirtualMachine` | Windows (e Linux, se precisar de VM completa) | 🔬 Validar tempo de boot e licenciamento Windows |
| `OrchardProvider` | Tart + Orchard em hosts Apple Silicon | macOS | 🔬 Licença Fair Source do Tart/Orchard e EULA da Apple |

O nome do provider entra no blueprint, então trocar de infraestrutura não exige mudar o Session Service.

## Dentro da sandbox: `agentd`

Binário Go único (Linux, Windows, macOS). Responsabilidades:

1. **Identidade:** troca a credencial posta no ambiente do container por um token de vida curta e o renova enquanto a sandbox estiver ligada ([ADR 0020](../adr/0020-acesso-do-agentd.md)).
2. **Conexão:** abre e mantém uma conexão de saída com o Relay (WebSocket ou gRPC bidirecional), com reconexão automática.
3. **Contexto:** recebe do Context Composer o pacote de contexto e o materializa no disco.
4. **Execução:** inicia o client pelo adaptador:
   - **interativo:** PTY dentro de `tmux` (a sessão sobrevive à desconexão do navegador);
   - **tarefa:** headless, com saída estruturada (stream JSON).
5. **Eventos:** normaliza a saída do client (mensagem, tool call, diff, custo, status) e publica no Relay.
6. **Platform MCP:** expõe o MCP da plataforma ao client via stdio e encaminha as chamadas pelo Relay.
7. **Saúde:** heartbeat, métrica de ociosidade, uso de recursos.
8. **Encerramento seguro:** antes de suspender ou destruir, envia o trabalho não commitado a um branch WIP, se a pessoa ativou isso ao criar a sandbox.

### Protocolo implementado (Fase 0)

Definido em `internal/protocol`. Duas famílias de conexão WebSocket, ambas abertas pelo `agentd`:

| Conexão | Mensagens |
|---|---|
| Controle (`/v1/agent/connect`) | `hello` (com os recursos que o `agentd` conhece, em `features`), `sessions` (relatório a cada 2 s, só quando muda, com as portas em escuta), `reply` (agentd → Relay); `open_terminal`, `watch_terminal`, `create_session`, `kill_session`, `send_input`, `suggest_input` (só com o agente parado; ADR 0025), `open_upload` (com a sessão em que o arquivo foi anexado), `attachments` e `open_attachment` (ADR 0042), `open_port`, `set_env`, `refresh_env` (as variáveis mudaram: buscar de novo), `workspace` (Relay → agentd) |
| Fluxo (`/v1/agent/streams/{id}`) | Terminal: frames binários com os bytes do PTY e `resize` em texto. Acompanhar: só do `agentd` para fora, frames binários com a tela e `size` em texto. Conduzir: o mesmo, e as teclas de quem conduz em frames binários no outro sentido. Upload: frames binários com o conteúdo, `eof`, e a resposta `upload_done`/`upload_error`. Anexo: no outro sentido, `attachment_size` em texto e depois o conteúdo; fecha com 4405 se o arquivo não existe. Porta: frames binários com os bytes da conexão TCP, nos dois sentidos |

Pedidos HTTP do `agentd` ao Relay, sempre com o token da sandbox, menos o primeiro:

| Método e rota | Função |
|---|---|
| `POST /v1/agent/renew` | Troca a credencial (`{"credential"}`) por um token e pela próxima credencial |
| `/v1/agent/mcp` | Ferramentas da plataforma |
| `/v1/agent/git/…` | Git do repositório da sandbox |
| `/v1/agent/profile` | Perfil de instruções e skills |

Os programas da sandbox não veem o token: as ferramentas passam por um endereço em `127.0.0.1` que o `agentd` abre, e o git pede a credencial a ele por um socket local.

API do Relay para a interface:

| Método e rota | Função |
|---|---|
| `GET /v1/sandboxes` | Sandboxes conectadas com sessões, atividade, últimas linhas da tela e portas abertas |
| `POST /v1/sandboxes/{id}/sessions` | Cria sessão (`{"name"}` opcional) |
| `DELETE /v1/sandboxes/{id}/sessions/{name}` | Encerra sessão |
| `GET /v1/sandboxes/{id}/sessions/{name}/terminal` | WebSocket do terminal |
| `GET /v1/sandboxes/{id}/sessions/{name}/watch` | WebSocket de quem acompanha a sessão (só o control plane chama; ADR 0021). O que vier do outro lado é descartado; 409 `sandbox_outdated` se o `agentd` não o conhece |
| `GET /v1/sandboxes/{id}/sessions/{name}/drive?driver=&control=` | WebSocket de quem conduz a sessão (só o control plane chama; ADR 0034). Exige o dono com o terminal aberto (409 `owner_away`) e fecha com 4410 quando ele digita e 4411 quando ele sai. O controle que ele tirou não abre de novo (409 `owner_typed` ou `owner_away`), e a lista de sandboxes o traz em `driveEnds` |
| `POST /v1/sandboxes/{id}/sessions/{name}/suggest` | Digita um texto que o dono aceitou, se o agente espera uma instrução (só o control plane chama; ADR 0025). Devolve o que houve; 409 com o motivo se nada foi digitado, ou `sandbox_outdated` se o `agentd` não o conhece |
| `POST /v1/sandboxes/{id}/uploads?name=&session=` | Anexo (corpo bruto, até 25 MB), guardado na pasta da sessão; devolve o caminho na sandbox |
| `GET /v1/sandboxes/{id}/sessions/{name}/attachments[/{file}]?born=` | Lista os anexos da sessão nascida em `born`, ou envia um deles (só o control plane chama; ADR 0042). 409 `sandbox_outdated` se o `agentd` não o conhece. Interrompido, aborta a conexão |
| `GET /v1/sandboxes/{id}/ports/{port}` | WebSocket ligado a uma porta TCP da sandbox, para o preview (só o control plane chama; ADR 0010) |
| `GET /v1/sandboxes/{id}/editor` | WebSocket ligado ao servidor SSH do `agentd`, para o editor da pessoa (ADR 0065) |
| `GET /v1/sandboxes/{id}/workspace?path=` | O que mudou no workspace (commits, arquivos e o diário do agente) ou, com `path`, o diff de um arquivo. Resposta de até 768 KB: o diff grande vem cortado |
| `PUT`, `DELETE /v1/sandboxes/{id}/env/{name}` | Grava ou apaga, na sandbox ligada, uma variável que a pessoa salvou depois de criá-la (`{"value"}`); o agentd a escreve em `~/.remote-agents/env`. É o caminho dos `agentd` anteriores às variáveis de time |
| `POST /v1/sandboxes/{id}/variables` | Avisa a sandbox ligada de que as variáveis dela mudaram; o `agentd` busca os valores no control plane, pelo Relay (ADR 0039) |

Erros seguem o envelope `{"error": {"code", "message"}}`, com códigos estáveis (`session_exists`, `session_not_found`, `sandbox_not_found`, `agent_timeout`…).

Cada sessão é uma sessão tmux num socket próprio do `agentd`; o terminal do navegador é um cliente tmux anexado. Fechar o navegador só desanexa: o agente continua trabalhando.

### Reservas dos gatilhos (warm pool)

O ambiente de uma sandbox (variáveis da pessoa, token do agentd, volumes) é fixado na criação, então não existe sandbox "de ninguém" esperando dono. A reserva é por **gatilho**: mesmo dono, blueprint e repositório das tarefas que ele abre.

- O dono escolhe de 0 a 2 reservas no gatilho. A automação, a cada volta (20 s), cria as que faltam, **desliga** as que já ficaram prontas (o agentd só conecta depois de clonar e rodar a preparação, então o disco guarda o clone e as dependências) e apaga as que sobraram, as de gatilhos apagados e as de outro blueprint ou repositório.
- A tarefa pega a reserva mais antiga numa operação atômica (`FOR UPDATE SKIP LOCKED`), troca o título e a liga. Se a reserva não subir, ela é apagada e a tarefa segue com uma sandbox nova.
- Ao ligar, o agentd traz o código novo do remoto quando o workspace está intocado (sem mudanças nem commits locais): só fast-forward, nada se perde. Vale para qualquer sandbox que volta assim.
- Reservas não aparecem na lista da pessoa, mas contam no limite de sandboxes dela.

### Linha do tempo e diff

Os hooks do Claude Code que já avisam a plataforma (pergunta, aprovação, fim do turno) também escrevem um **diário** ao lado de cada aviso: instrução recebida, arquivo editado, comando rodado, consulta à internet, subagente, ferramenta da plataforma, falha e fim do turno. Leituras e buscas ficam de fora, para o diário mostrar o que mudou algo. Cada linha é cortada em 300 caracteres e o arquivo gira em 256 KB; o diário sobrevive ao reinício da sandbox.

O `agentd` responde `workspace` juntando o diário com o `git` do workspace: commits da branch desde a branch padrão do remoto (merge-base), arquivos alterados com `+`/`−` e os novos fora do git. Como o repositório é do agente, o `git` roda sem nada que o repositório possa executar (`core.fsmonitor`, hooks, `diff.external` e textconv desligados), não segue links simbólicos e só mostra o diff de arquivos da lista de mudados. Na interface, tudo o que vem da sandbox é texto.

Outros processos opcionais na sandbox: `code-server` (IDE no navegador, sob demanda) e as portas da aplicação, que o dono abre no navegador pelo preview, sempre via Relay.

## Armazenamento

Hoje são usados o Postgres, o OpenBao e os volumes das sandboxes; NATS, MinIO e Harbor são planejados.

| Dado | Onde |
|---|---|
| Estado do domínio (usuários, sessões, blueprints, regras) | Postgres (CloudNativePG) |
| Eventos em tempo real e roteamento do Relay | NATS JetStream |
| Gravações de sessão, cifradas ([ADR 0064](../adr/0064-gravar-sessoes.md)) | Postgres |
| Ids das contas dos agentes, sem token nem senha ([ADR 0067](../adr/0067-conta-do-login-dos-agentes.md)) | Postgres |
| Artefatos, assets de temas | MinIO (S3) |
| Secrets | OpenBao |
| Imagens | Harbor |
| Código do usuário | PVC do workspace (`/workspace`) |
| Configuração e histórico do client | PVC por sandbox (`~/.agent-home`), apagado com ela |
| Login do client | PVC por usuário (`~/.agent-login`) |

## Modelo de dados (núcleo)

```mermaid
erDiagram
    ORGANIZATION ||--o{ TEAM : possui
    TEAM ||--o{ PROJECT : possui
    TEAM ||--o{ MEMBER : tem
    PROJECT ||--o{ REPOSITORY : referencia
    ORGANIZATION ||--o{ BLUEPRINT : define
    BLUEPRINT ||--o{ BLUEPRINT_VERSION : versiona
    ORGANIZATION ||--o{ AGENT_CLIENT : habilita
    ORGANIZATION ||--o{ SECRET_REF : guarda
    ORGANIZATION ||--o{ CONTEXT_LAYER : define
    ORGANIZATION ||--o{ TRIGGER_RULE : define
    ORGANIZATION ||--o{ THEME : instala
    USER ||--o{ WORKSPACE : possui
    BLUEPRINT_VERSION ||--o{ WORKSPACE : origina
    WORKSPACE ||--o{ SESSION : executa
    AGENT_CLIENT ||--o{ SESSION : usado_em
    SESSION ||--o{ SESSION_EVENT : gera
    SESSION ||--o{ RECORDING : grava
    SESSION ||--o{ MERGE_REQUEST_LINK : produz
```

`SECRET_REF` guarda só o caminho no OpenBao, o escopo e o modo de entrega (`env`, `file` ou `proxy`), nunca o valor. `AUDIT_LOG` é append-only e fica fora do diagrama por ligar-se a todas as entidades.
