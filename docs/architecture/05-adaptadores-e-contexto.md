# 05 — Adaptadores e contexto

## Adaptadores de client

> **Em andamento.** O Claude Code e o OpenCode funcionam hoje, cada um com um adaptador em `internal/adapter` (interface `adapter.Adapter`, descrita abaixo em "Interface no código"). O control plane e o `agentd` perguntam ao adaptador, em vez de conferir se o agente é o Claude Code; um teste impede o control plane de importar `internal/claudecode`. A interface mais ampla da seção seguinte (instalação, eventos normalizados, contexto) é o destino.

### Agente por sessão

O blueprint define o **ambiente**; o agente é escolhido em cada sessão, entre os **homologados** pelo administrador (Configurações > Agentes, `PUT /agents`). Assim, N ambientes e M agentes não viram N × M blueprints, e a mesma sandbox pode ter uma sessão do Claude Code e outra do OpenCode sobre o mesmo código.

- O catálogo soma os agentes que vêm com a plataforma (Claude Code e OpenCode, um por adaptador em `internal/adapter`) e os **cadastrados** pelo administrador em Configurações > Agentes homologados (`POST /agents/custom`). Um agente cadastrado nasce fora da homologação.
- O cadastro tem o executável e as opções fixas como lista de argumentos: a plataforma põe as aspas, então nenhum argumento vira outro comando, e o executável é só um nome, sem caminho. Também tem a forma da primeira mensagem (argumento, opção como `--prompt` ou nenhuma), os destinos da internet, as variáveis de que ele precisa e os passos de instalação.
- **Launcher.** Um client que abre outro (como `acme launch claude`) é cadastrado "baseado em" um agente conhecido. Baseado no Claude Code, a sessão recebe `--mcp-config="$AGENTD_MCP_CONFIG"`, que o launcher precisa repassar; o `agentd` põe essa variável em cada sessão. Baseado no OpenCode, a configuração global dele já vale. Os alertas de pergunta e de variável vêm das chamadas ao Platform MCP e funcionam em qualquer caso; os que dependem dos hooks do Claude Code (permissão, plano, fim de turno) e a retomada da conversa, não.
- **Instalação por imagem própria.** Os passos de instalação (RUN, ENV) rodam sobre a imagem base, no mesmo build isolado dos blueprints, com `AGENT_HOME` (e o prefixo do npm) em `/opt/agents/<id>`. Só essa pasta vai para a imagem do agente, que precisa deixar o executável em `bin/`. Ela é montada só para leitura em cada sandbox criada depois (volume de imagem no Kubernetes, `--mount type=image` no Docker), e o `agentd` põe `/opt/agents/*/bin` no fim do PATH das sessões: as ferramentas do projeto têm precedência. Um pacote npm usa o Node do blueprint.
- **Dois agentes com o mesmo comando.** O executável, os argumentos e a variável da pasta de estado podem se repetir, como no agente de produção e na cópia de homologação dele. A sessão leva o id do agente até o `agentd`: um cadastrado com instalação própria roda sempre a dele, e um com pasta de estado (`stateEnv`) usa a dele; a entrada de login faz o mesmo. Os da plataforma continuam seguindo a precedência das ferramentas do projeto. Sem instalação própria, a cópia roda o executável da base ou o do blueprint; sem pasta de estado, usa o login do original. Um `agentd` de antes desta regra ignora o id e segue o PATH, e poderia rodar a produção no lugar da homologação. Por isso, quando outro agente de mesmo comando está homologado ou foi cadastrado antes do escolhido (e pode ter sido desligado depois de a sandbox nascer), a sessão, o gatilho e a tarefa agendada só abrem numa sandbox cujo `agentd` declara o recurso `session-agent` ao conectar. Nas outras, o Relay recusa, e a mensagem pede uma sandbox nova; se ela também for recusada, o blueprint usa a imagem base antiga: salve uma versão nova dele.
- **Duplicar.** Em Configurações > Agentes homologados, **Duplicar** abre o cadastro preenchido com o de outro agente. O nome e o identificador mudam, e a cópia nasce fora da homologação. A de um agente da plataforma vira um cadastrado baseado nele. A do Claude Code não retoma a conversa depois de suspender a sandbox, como todo cadastrado baseado nele.
- A instalação roda ao cadastrar, ao mudar os passos e ao salvar depois de uma falha; até a imagem nova ficar pronta, vale a anterior. O agente só é homologado depois de instalado. Sem passos, o executável precisa estar na imagem do blueprint. A sessão com um agente que não está na sandbox nem abre: o `agentd` confere o executável e pede uma sandbox nova. Um agente que sai com erro, ou em menos de 5 segundos, deixa na tela o que disse e o código de saída, até a pessoa teclar Enter (ou por 10 minutos): sem isso, a sessão fechava e o motivo se perdia.
- A instalação alcança os destinos já liberados (os da instalação, como npm, PyPI e GitHub, e os do administrador) e os **destinos só da instalação** do cadastro (`installHosts`): de onde o executável é baixado. Eles entram na allowlist só enquanto a instalação roda, então as sandboxes não os alcançam depois. A instalação espera o proxy de saída buscar a allowlist antes de começar, e roda sem cache: reinstalar baixa a versão nova, e um passo que falhou sem acusar erro (`curl | sh`) não fica guardado.
- **Login próprio.** Um client que autentica a pessoa por conta dele tem um comando de login (`login`, como `acme login --remote`, com o mesmo executável). Toda sessão é um agente, nunca um shell, então o comando vira uma entrada à parte na Nova sessão ("Acme: entrar", id `<id>-login`), homologada junto com o agente: a pessoa abre essa sessão uma vez e depois usa o agente. A entrada não é editada nem homologada sozinha.
- **Pasta de estado.** `stateEnv` é a variável em que o client lê onde guardar o login e a configuração (como `ACME_HOME`). Com o agente homologado, cada sandbox nova a recebe apontando para `<volume de login>/<id>`, compartilhado entre as sandboxes da pessoa: o login é feito uma vez. Se dois agentes usam a mesma variável, cada sessão recebe a pasta do seu.
- No Kubernetes, a política de admissão das sandboxes só aceita volume de imagem com as imagens de agentes do registry da plataforma.
- Sem escolha, a sessão usa o `agent` do blueprint (com as opções dele), se estiver homologado; senão, o padrão do administrador. Se mais de um homologado tem o comando do blueprint, vale o padrão do administrador ou, se não for nenhum deles, o cadastrado há mais tempo (os da plataforma contam como os mais antigos): uma cópia não toma o lugar do original pelo nome. As opções do blueprint valem para qualquer agente com o comando dele.
- **Tarefas autônomas.** Gatilhos e tarefas agendadas também escolhem o agente (`agent`; vazio, o mesmo critério da sessão). O Claude Code e os launchers dele começam a conversa da tarefa com um id e a retomam por ele a cada comentário, com o modo de permissão do gatilho. Os outros agentes recebem só a instrução, no formato de cada um; ao retomar, recebem também o contexto da tarefa (título, projeto e branch), porque a conversa anterior não volta. Um agente sem primeira mensagem (como a entrada de login) não executa tarefas. Se o agente sair da homologação, a próxima tarefa falha com o motivo e a sandbox dela é apagada.
- Pelo Platform MCP, o agente abre sessões com o padrão da sandbox ou com outro agente homologado (`open_session` com `agent`); a entrada de login fica de fora, porque espera a pessoa no terminal.
- Os destinos de um agente entram na allowlist enquanto ele estiver homologado, com a origem "agente" em Configurações > Rede, onde o administrador também pode desligá-los.
- **Agentes da plataforma em imagens próprias.** O Claude Code e o OpenCode não estão na imagem base: cada um tem a sua (`deploy/images/agent-claude.Dockerfile` e `agent-opencode.Dockerfile`), construída junto com as imagens da plataforma e montada em `/opt/agents/<id>` como a dos cadastrados (`CP_AGENT_IMAGES`, no Helm `images.agents`). Trocar a versão é reconstruir essa imagem e reimplantar, sem reconstruir os blueprints; a sandbox nova pega a versão nova. Sem a imagem configurada, o agente precisa estar na imagem do blueprint. Um blueprint construído sobre uma imagem base antiga ainda traz o agente dele em `~/.local/bin`, que vem antes no PATH: reconstrua-o para usar a versão da plataforma.
- No blueprint, `agent` só aceita o executável exato de um agente conhecido (ou o de um blueprint do catálogo): o comando é digitado num shell, e `claude && bash` abriria esse shell.

### Interface no código

`adapter.Adapter` (`internal/adapter`) diz o que cada agente que vem com a plataforma sabe fazer:

| Método | Claude Code | OpenCode |
|---|---|---|
| `ID`, `Name`, `Binary`, `Hosts`, `PromptFlag` | entrada do catálogo; mensagem como argumento | entrada do catálogo; mensagem por `--prompt` |
| `Conversations`, `TaskOptions` | conversa da tarefa pelo id (`--session-id`, `--resume`) e modo de permissão | não: a tarefa que continua recebe o contexto na mensagem |
| `ContinueLatest` | `--continue`, usado depois da troca de sandbox | não: o aviso da troca vai numa conversa nova |
| `Attach` | `claude attach <id>`, para os agentes em segundo plano | não há |
| `WithTools`, `LauncherOptions` | Platform MCP por `--mcp-config`, também nos launchers | lido da configuração que o `agentd` grava |
| `Env` | pasta de configuração da sandbox e de login compartilhada | nenhuma |
| `LoginFile`, `LoginAccount`, `SameAccount`, `AccountHint` | `.credentials.json`; o id da organização e o da conta; `claude auth status` | nenhum: o login acaba com a sandbox |
| `SkillsDir` | `/etc/claude-code/.claude/skills`, a pasta gerenciada | `/etc/remote-agents/skills`, na chave `skills` da configuração |
| `MCPConfig` | O arquivo de `--mcp-config` | A chave `mcp` da configuração |

Um agente cadastrado usa o adaptador da base dele (`Base`); sem base, o genérico, que só abre o agente e não conhece skills: recebe um índice delas nas instruções. Se ele divide o login (`stateEnv`), a plataforma não sabe [de que conta é](../operations/login-dos-agentes.md), e a tela diz isso. O que só o Claude Code faz dentro da sandbox (hooks dos alertas, [saber se ele espera uma instrução](#saber-se-o-agente-espera-uma-instrução), agentes em segundo plano e retomada depois de suspender) continua nos tipos `Claude*` do `agentd`.

### Destino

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
| Instalação | Instalador nativo oficial (canal estável) numa imagem própria, montada em `/opt/agents/claude` |
| Interativo | `claude` dentro do `tmux` |
| Tarefa | `claude -p` com saída em stream JSON |
| Auth | Login interativo do usuário; `ANTHROPIC_API_KEY`; Bedrock/Vertex via variáveis do provedor |
| Contexto | `CLAUDE.md`, managed settings, `.mcp.json`, skills e hooks |
| Eventos | Stream JSON no modo tarefa; hooks para enviar tool calls no modo interativo |

#### Alertas da sessão

O `agentd` abre cada sessão com hooks próprios (`--settings`), que avisam a plataforma quando ela precisa da pessoa:

| Alerta | Quando | Some quando |
|---|---|---|
| `approval` | Pede permissão para usar uma ferramenta há mais de 2 s | A pessoa responde, ou o modo automático decide |
| `question` | Faz uma pergunta ou um servidor MCP pede um dado | A pessoa responde |
| `plan` | Apresenta um plano | A pessoa aprova ou rejeita |
| `error` | O turno falhou (login vencido, limite de uso) | Chega uma nova instrução |
| `done` | Terminou e espera a próxima instrução | A pessoa abre a sessão |

Cada hook chama `agentd hook <arquivo>`, que atualiza o estado da sessão sem nunca atrapalhar o agente. Digitar na sessão conta como resposta. Os textos vêm da sandbox: são limpos, limitados e só exibidos.

Para qualquer agente, com ou sem hooks, as perguntas (`ask_human`) e os pedidos de variável (`request_secret`) também viram alerta pelas próprias chamadas ao Platform MCP:

1. O `agentd` abre cada sessão com a variável `AGENTD_SESSION` (o nome dela), e a configuração MCP de cada agente a envia no cabeçalho `X-Remote-Agents-Session`.
2. O control plane, depois de registrar o pedido, manda ao `agentd` uma anotação (`session_note`) para aquela sessão, em segundo plano: a ferramenta do agente não espera por ela.
3. O `agentd` mostra a anotação como alerta `question` quando os hooks não trazem outro. Ela some quando a pessoa digita na sessão; a de variável, quando a variável chega e a sessão é avisada.

O cabeçalho vem da sandbox, mas só alcança sessões dela: a sandbox é a que o Relay autenticou pelo token.

Ficam sem alerta os agentes em segundo plano ainda não abertos e as sessões cujo blueprint já usa `--settings`.

#### Saber se o agente espera uma instrução

Uma [sugestão aceita](../adr/0025-sugerir-na-sessao.md) só é digitada com o agente parado. Os mesmos hooks dizem isso, no campo `input` da sessão:

| `input` | Quando | A sugestão |
|---|---|---|
| `ready` | O último turno terminou, e nada roda em segundo plano | é digitada |
| `busy` | Trabalha numa instrução, tem mensagem na fila, ou a pessoa já respondeu e a ferramenta roda | é recusada |
| `waiting` | Há um pedido de permissão, uma pergunta ou um plano na tela, desde o primeiro instante | é recusada |
| ausente | Recém-aberto, interrompido, terminado ou parado por um erro, que pode abrir um menu; ou não se sabe | só copiar |

O `agentd` também anota se a pessoa digitou algo que pode ter ficado na linha. As respostas que o próprio terminal dá e as teclas de um menu aberto não contam. A linha volta a contar como vazia quando a última entrada foi um Enter com o agente parado e o `UserPromptSubmit` veio em até 5 segundos.

O `UserPromptSubmit` sozinho não prova isso. Conferido no Claude Code 2.1.352, com um modelo simulado:

| Situação | O que o client avisa | O rascunho |
|---|---|---|
| Mensagem mandada com ele trabalhando | `UserPromptSubmit` ao entrar na fila, com o `prompt_id` do turno em curso | fica na linha |
| A mensagem sai da fila | Nada. Se uma ferramenta terminou antes, ela entra no mesmo turno; senão, há um `Stop` e outro turno começa sem aviso | fica na linha |
| Despertar agendado | `UserPromptSubmit`, sem ninguém digitar | fica na linha |
| Um hook `Stop` do repositório o faz continuar | O mesmo `Stop` de quem parou; só o seguinte traz `stop_hook_active` | fica na linha |

Por isso um `Stop` com mensagem na fila deixa a sessão em `busy` até o próximo. O último caso não dá para distinguir na hora, e é um limite conhecido.

**Para outro client ganhar isso**, o tipo dele no `agentd` preenche `Suggestion.Prompt`, como `ClaudeHooks.Suggest`. Sem ele, vale o padrão: nada é digitado, e a interface oferece copiar. É o caso do OpenCode e dos agentes cadastrados sem base.

🔬 Antes de implementar, conferir na documentação atual do Claude Code as flags exatas, o formato do stream JSON e os pontos de hook disponíveis.

### Adaptador `opencode` (segundo)

| Item | Abordagem |
|---|---|
| Instalação | Binário da release numa imagem própria, com versão fixa (`OPENCODE_VERSION`), montada em `/opt/agents/opencode` |
| Interativo | `opencode` dentro do `tmux`; a primeira mensagem vai por `--prompt` (o argumento dele é a pasta) |
| Auth | Os modelos gratuitos do OpenCode Zen dispensam conta; provedores próprios pelo login dele ou por variáveis de ambiente |
| Contexto | `~/.config/opencode/opencode.json`, refeito a cada início do `agentd`, em toda sandbox: Platform MCP (pelo endereço local do `agentd`; o token não vai para o disco), instruções da empresa e dos perfis (`instructions`), skills dos perfis (`skills`), atualização automática e compartilhamento de sessões desligados |
| Alertas | Pergunta e pedido de variável, pelas chamadas ao Platform MCP (ver "Alertas da sessão"). Sem hooks, não há alerta de permissão, de plano nem de fim de turno, e as sugestões de quem acompanha a sessão são só para copiar |

O compartilhamento fica desligado porque publica a conversa num link externo, fora da plataforma. Uma variável salva chega à sandbox, e a sessão que a pediu é avisada, como no Claude Code.

## Injeção de contexto

> **Hoje** existem as instruções da instalação e do blueprint, as do gatilho e os [perfis](#perfis-e-skills). O `ContextBundle` abaixo, com políticas, MCPs e hooks, é o destino.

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

### Perfis e skills

Instruções e skills que a organização, o time e a pessoa escrevem na interface ([ADR 0016](../adr/0016-perfis-e-skills.md), [como usar](../operations/perfis-e-skills.md)).

```mermaid
sequenceDiagram
    participant A as agentd
    participant R as Relay
    participant C as Control plane
    A->>R: GET /v1/agent/profile (token da sandbox)
    R->>C: pedido com a sandbox autenticada
    C->>C: compõe organização + time da sandbox + dono
    C-->>A: instruções, skills e hash
    A->>A: confere o hash e grava nas pastas da plataforma
    A->>C: aplicado, ou o motivo da falha (pelo Relay)
```

- **Composição** (`internal/controlplane/profiles`): instalação, organização, time, pessoa e blueprint, nessa ordem, cada parte com a origem. Entre skills de mesmo nome vale a de cima. Sem perfis, o texto é idêntico ao de antes.
- **Na sandbox:** as instruções entram no mesmo arquivo das outras (`/etc/claude-code/CLAUDE.md`, que o OpenCode também lê). As skills vão para as pastas de `adapter.SkillsDirs()`, que são só da plataforma: o `agentd` troca cada skill de uma vez e apaga o que saiu do perfil. As pastas pertencem ao `root` da imagem, então ninguém as troca por um link, e o que está em `~/.claude` e no repositório não é tocado.
- **Servidores MCP** ([ADR 0051](../adr/0051-servidores-mcp-pela-plataforma.md)): vão no mesmo pacote, só com id e nome, e o `agentd` os escreve na configuração ao lado das ferramentas da plataforma, com o endereço local dele. O genérico não tem `MCPConfig`, e a tela diz que ele não os recebe.
- **Quando:** antes das primeiras sessões, em toda partida, e quando a pessoa pede. O control plane compara o hash aplicado com o de agora e mostra "Há perfil novo".
- **Sem resposta da plataforma** em 10 segundos, a sandbox abre com o último perfil e tenta de novo em segundo plano.

## Platform MCP

MCP server da plataforma: dá ao agente um jeito padronizado de falar com ela, igual em todos os clients.

```mermaid
flowchart LR
    cc[Agente] -->|"MCP por HTTP em 127.0.0.1"| agentd[agentd]
    agentd -->|"HTTP(S) + token do momento"| relay[Relay]
    relay -->|"token interno + id da sandbox"| cp[Control plane]
    cp --> prop[(Propostas)]
    prop -->|aprovação na interface| bp[Blueprint]
```

- O control plane define as ferramentas (`internal/controlplane/api/agenttools.go`): mudá-las não exige refazer as imagens.
- O Relay confere o token do agente e informa a sandbox. O agente não escolhe em nome de quem age.
- O agente fala com o `agentd` da própria sandbox, em `127.0.0.1`, e é ele que põe o token do momento: um agente aberto há dias não percebe as renovações ([ADR 0020](../adr/0020-acesso-do-agentd.md)).
- O `agentd` grava `~/.remote-agents/mcp.json` e abre o Claude Code com `--mcp-config`. Os MCPs que a pessoa configurar continuam valendo; um `managed-mcp.json` os bloquearia.

| Ferramenta | Função | Estado |
|---|---|---|
| `get_environment` | Descreve a sandbox: blueprint e recursos (memória, processadores, disco, Docker), repositório, destinos da internet liberados, nomes das variáveis que ela recebe agora, proposta pendente | ✅ |
| `list_blueprints` | Lista os blueprints, com os recursos de cada um | ✅ |
| `move_to_blueprint` | Continua o trabalho numa sandbox de um blueprint com mais recursos: leva o workspace e a conversa, abre a sessão que segue de onde parou, aponta a tarefa e a issue para ela e apaga a anterior. Só aceita um blueprint maior; se a troca falhar, o agente volta à sandbox anterior | ✅ |
| `propose_blueprint` | Propõe um blueprint com o workspace atual; uma pessoa aprova | ✅ |
| `read_blueprint` | Lê o devcontainer.json e o Dockerfile de um blueprint | ✅ |
| `propose_blueprint_change` | Propõe mudança nesses arquivos; uma pessoa aprova | ✅ |
| `open_session` | Abre outra sessão na mesma sandbox (até 10), com o agente padrão ou outro homologado (`agent`), com registro na auditoria | ✅ |
| `list_memory`, `read_memory`, `save_memory` | Memória dos agentes (abaixo); só aparecem se a pessoa a ligou | ✅ |
| `report_progress` | Registra o andamento (plano pronto, testes passando) na atividade da sandbox, que a pessoa acompanha sem abrir o terminal | ✅ |
| `ask_human` | Pede uma decisão à pessoa e termina a vez do agente: a sessão fica com o alerta de pergunta, com o texto, e a pergunta também vai para a issue de origem, se houver. A resposta chega como a próxima mensagem (pelo terminal ou por comentário na issue) | ✅ |
| `request_secret` | Pede à pessoa uma variável que falta (nome e motivo), com registro na auditoria e, se houver, comentário na issue de origem, sem valor. A pessoa salva em Configurações > Variáveis (o alerta do pedido leva ao formulário com o nome preenchido); a plataforma entrega em segundo plano às sandboxes ligadas dela, em paralelo e com prazo por sandbox, em `~/.remote-agents/env`, e o agentd avisa a sessão que pediu. Sandboxes com agentd anterior a esta versão só recebem ao ser suspensas e retomadas. O valor nunca passa pela conversa. Se ela já tinha a variável, a entrega é imediata. Nomes da plataforma são recusados. O que a pessoa salva é dela: o agente não escolhe nem altera uma variável de time | ✅ |
| `open_merge_request` | Cria MR/PR draft no repositório da sandbox, com a conta da pessoa | ✅ |
| `comment_issue` | Comenta na issue que abriu a sandbox (só nela) | ✅ |
| `read_ci_failure` | Lê a falha do CI do MR ou PR da tarefa, com o fim dos logs ([guia](../operations/correcao-do-ci.md)) | ✅ |
| `update_issue` | Fecha, reabre e muda as labels da issue que abriu a sandbox (só nela) | ✅ |
| `move_issue` | Move o cartão dessa issue de coluna: Status no GitHub Projects, listas do quadro no GitLab. Com o [quadro ligado ao gatilho](../operations/trabalhar-pelo-quadro.md), quem move é a plataforma, e o agente só a usa para outras colunas | ✅ |
| `get_ticket` | Lê a issue que abriu a sandbox como está agora: texto, estado, labels e os 20 comentários mais recentes. Cada texto diz se o autor pode dar instruções ao agente (o dono do gatilho ou quem ele liberou); o resto é informação de terceiros | ✅ |
| `list_preview_urls` | Lista os endereços fixos das portas abertas na sandbox, para o agente dizer à pessoa onde ver a aplicação. Só existe com o preview configurado; só o dono abre os endereços (ADR 0010) | ✅ |
| `browser_open`, `browser_read`, `browser_click`, `browser_type`, `browser_wait`, `browser_screenshot`, `browser_logs` | Conduzem o [navegador sem tela da sandbox](../operations/navegador.md). O texto da página volta marcado como conteúdo de terceiros, e os prints ficam para o dono. Só existem nos blueprints que o ligam (ADR 0036) | ✅ |
| `publish_screenshot` | Publica no MR da tarefa um print da própria sessão, até o limite do gatilho. Só existe quando o gatilho e a regra `sandbox.publishPrints` deixam, e o servidor de código aceita imagens ([ADR 0047](../adr/0047-print-no-mr.md)) | ✅ |

O que sai por `open_merge_request`, `comment_issue` e pelas perguntas na issue leva o rodapé que [identifica o agente](../operations/autoria-no-git.md). O servidor sabe a sessão pelo cabeçalho que o `agentd` põe na configuração do MCP; um client que não o repassa recebe a autoria da origem da sandbox. Esse cabeçalho é informação da sandbox; o que o servidor garante é a origem dela (a pessoa ou uma tarefa). O nome é o do catálogo, e nada disso depende do client.

### Identificação nos commits

Nas sessões do agente, o `git` do `PATH` é o `agentd`, que chama o git de verdade. Fora delas, como num `docker exec`, é o git da imagem. Em `git commit`, ele acrescenta as linhas da sessão com `--trailer`; nos outros comandos, só repassa. As linhas chegam do control plane na abertura da sessão e ficam guardadas no volume da sandbox, para sobreviver a uma suspensão. Não há hook: os do repositório rodam como sempre.

### Memória dos agentes

Notas curtas sobre o que os agentes aprenderam. Nasce desligada; a pessoa liga em Configurações > Memória, onde lê, edita e exclui tudo.

- **Aos poucos**: o agente recebe só o aviso de que há memória. `list_memory` traz título e resumo (até 40 por consulta, com busca), e `read_memory` abre uma nota. Nada entra no contexto sem o agente pedir.
- **Dois escopos**: notas do repositório da sandbox e notas gerais. O agente não vê as de outro repositório.
- **Por pessoa**: só os agentes dela leem e gravam. Memória comum a um time fica para depois, com aprovação, pela mesma regra abaixo.
- **A pessoa tem a última palavra**: o agente não sobrescreve uma nota que ela escreveu ou editou.
- Limites: 4.000 caracteres por nota e 200 notas por repositório.

**Sessões em segundo plano:** o `agentd` consulta `claude agents --json` e mostra as sessões abertas com `claude --bg`. Ao abrir uma na interface, a plataforma cria uma sessão com `claude attach`; encerrar usa `claude stop`.

**Regra:** ferramenta que afeta outras pessoas só propõe. O agente lê conteúdo não confiável (issues, repositórios) e pode ser induzido a agir; a decisão é de quem vê a proposta inteira na interface.
