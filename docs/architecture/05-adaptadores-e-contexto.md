# 05 — Adaptadores e contexto

## Adaptadores de client

O Claude Code é o primeiro client, mas não o único. Cada client entra na plataforma por um **adaptador**, que esconde as diferenças de instalação, autenticação, execução e formato de saída.

```go
// AgentAdapter descreve como a plataforma opera um client de agente.
type AgentAdapter interface {
    ID() string // ex.: "claude-code"

    // Install devolve os passos de instalação usados pelo Image Builder,
    // com a versão do client fixada.
    Install(version string, os OS) InstallPlan

    // AuthModes lista os modos de autenticação suportados.
    AuthModes() []AuthMode // interactive-login | api-key | cloud-provider

    // InteractiveCommand monta o comando para rodar no PTY.
    InteractiveCommand(s SessionSpec) Command

    // TaskCommand monta o comando headless com saída estruturada.
    TaskCommand(s SessionSpec, prompt string) Command

    // ParseEvents converte a saída do client em eventos normalizados.
    ParseEvents(r io.Reader) (<-chan Event, error)

    // RenderContext escreve o contexto da plataforma no formato do client.
    RenderContext(ctx ContextBundle, fs WritableFS) error
}
```

Os adaptadores rodam no `agentd` (execução, eventos, contexto) e no Image Builder (instalação).

### Eventos normalizados

Independente do client, a UI recebe os mesmos tipos de evento:

| Evento | Conteúdo |
|---|---|
| `message` | Texto do agente ou do usuário |
| `tool_call` / `tool_result` | Ferramenta, argumentos resumidos, resultado, duração |
| `file_change` | Arquivo, tipo de mudança, diff |
| `status` | `thinking`, `waiting_input`, `idle`, `done`, `error` |
| `usage` | Tokens e custo, quando o client informa |
| `platform` | Chamadas ao Platform MCP (progresso, pedido de ajuda) |

Se o client não oferece saída estruturada no modo interativo, a sessão mostra só o terminal, e a timeline usa os eventos que vierem de hooks e do Platform MCP.

### Adaptador `claude-code` (primeiro)

| Item | Abordagem |
|---|---|
| Instalação | Instalador oficial, versão fixada no blueprint |
| Interativo | `claude` dentro do `tmux` |
| Tarefa | `claude -p` com saída em stream JSON |
| Auth | Login interativo do usuário; `ANTHROPIC_API_KEY`; Bedrock/Vertex via variáveis do provedor |
| Contexto | `CLAUDE.md`, managed settings, `.mcp.json`, skills e hooks |
| Eventos | Stream JSON no modo tarefa; hooks para enviar tool calls no modo interativo |

🔬 Antes de implementar, conferir na documentação atual do Claude Code as flags exatas, o formato do stream JSON e os pontos de hook disponíveis.

## Injeção de contexto

Quando a sessão sobe, o **Context Composer** monta o contexto em camadas e o adaptador o escreve no formato do client.

```mermaid
flowchart LR
    org[Camada empresa<br/>padrões, segurança]
    team[Camada time<br/>convenções]
    repo[Camada repositório<br/>AGENTS.md / CLAUDE.md do repo]
    task[Camada tarefa<br/>issue, MR, instruções da regra]
    cc[Context Composer]
    bundle[ContextBundle]
    a1[Adaptador claude-code]
    a2[Outro adaptador]

    org --> cc
    team --> cc
    repo --> cc
    task --> cc
    cc --> bundle
    bundle --> a1 -->|CLAUDE.md, settings, .mcp.json| f1[(Sandbox)]
    bundle --> a2 -->|AGENTS.md, config própria| f2[(Sandbox)]
```

### Conteúdo do `ContextBundle`

| Parte | Exemplo |
|---|---|
| **Instruções** | Padrões de código da empresa, como abrir MR, idioma, convenções |
| **Políticas** | Comandos e ferramentas bloqueados (no Claude Code, via managed settings, que o usuário não sobrescreve) |
| **MCP servers** | Platform MCP + MCPs aprovados (GitLab, GitHub, documentação interna) |
| **Skills e hooks** | Skills aprovadas pela empresa; hooks de auditoria |
| **Dados da tarefa** | Issue, MR, comentário que disparou a sessão |

Regras:

- Camadas de cima não podem ser enfraquecidas pelas de baixo: uma política da empresa vale mesmo que o repositório diga o contrário.
- As instruções do repositório são lidas do próprio repositório, então são tratadas como **dados não confiáveis** para fins de política.
- Todo bundle é versionado e registrado na sessão, para saber com que contexto o agente trabalhou.

## Platform MCP

MCP server da plataforma, exposto ao client pelo `agentd` (stdio) e encaminhado pelo Relay. Dá ao agente um jeito padronizado de falar com a plataforma, igual em todos os clients.

| Ferramenta | Função |
|---|---|
| `report_progress` | Atualiza o status da tarefa na UI |
| `ask_human` | Pede uma decisão ao dev; a sessão fica em `waiting_input` e o dev recebe notificação |
| `request_secret` | Pede acesso a um secret; exige aprovação e é auditado |
| `open_merge_request` | Cria MR/PR draft com o template da empresa |
| `get_ticket` | Lê a issue ou o ticket ligado à sessão |
| `list_preview_urls` | Informa as URLs de preview disponíveis |

🔬 Spike: validar latência e confiabilidade do MCP encaminhado pelo Relay.
