# 06 — Blueprints

Blueprint é a definição versionada de um ambiente. Serve para não construir o ambiente do zero a cada sessão.

## Como está hoje

Há dois tipos de blueprint, e nenhum usa linguagem própria:

| Tipo | Onde é definido | Quem cria |
|---|---|---|
| Catálogo da empresa | `deploy/blueprints/<id>.devcontainer.json` (no Helm, `catalog` em `values.yaml`); editável pela interface por administradores | Quem administra a plataforma |
| Salvo | Cópia do workspace de uma sandbox, com registro no banco | Qualquer pessoa, pelo menu da sandbox ou pedindo ao agente; aberto a toda a organização ou só a um time |

Campos do catálogo:

```jsonc
{
  "name": "Linux + Claude Code",
  "image": "registry.empresa/sandbox:1.0",   // opcional; sem ela, a imagem padrão
  "hostRequirements": { "cpus": 2, "memory": "2gb", "storage": "20gb" },
  "postStartCommand": "command -v uv || curl -LsSf https://astral.sh/uv/install.sh | sh",
  "customizations": {
    "remote-agents": {
      "description": "Debian com git, tmux e Claude Code.",
      "agent": "claude",                      // obrigatório no catálogo
      "instructions": ["O código fica em ~/workspace."],
      "checks": ["git --version"],            // opcional; roda no teste de cada versão
      "browser": true                         // opcional; navegador sem tela para o agente
    }
  }
}
```

As instruções da empresa, entregues a todo agente, ficam em `org-context.md`, na mesma pasta.

O `postStartCommand` roda no workspace, sem root, antes de as sessões abrirem, por até 10 minutos. Ele repete a cada início porque só o workspace e o login do agente persistem; escreva-o para poder rodar de novo. Enquanto roda, a sandbox aparece como "conectando". A saída fica em `~/.remote-agents/setup.log` e, se falhar, a sandbox abre assim mesmo e o agente é avisado. Os downloads passam pelo proxy de saída: o domínio precisa estar liberado.

`hostRequirements` é o **limite** da sandbox, não o mínimo: até 16 processadores, de 512 MB a 16 GB de memória e de 5 a 100 GB de disco (`storage`). Sem ele, valem 2 processadores e 2 GB de memória, ou o dobro com Docker, e o disco padrão da instalação. No Kubernetes, o agente e o Docker da sandbox ficam com metade de cada recurso. O disco só é limitado no Kubernetes, com uma StorageClass que respeite o tamanho do volume; no Docker local, `storage` não tem efeito.

O administrador pode oferecer um catálogo de tamanhos em **Configurações → Tempos e limites**. Nele, `customizations.remote-agents.size` diz com qual o blueprint começa, e a pessoa pode escolher outro ao criar ou retomar. O tamanho troca os processadores e a memória; o disco continua o do blueprint. Um nome que não está no catálogo não impede de criar: valem os recursos do blueprint, até os do maior tamanho permitido.

### Quando a sandbox não basta

O agente sabe o que tem: o contexto da sessão traz memória, processadores, disco e Docker da sandbox, e `get_environment` e `list_blueprints` informam os recursos de cada blueprint. Três mecanismos evitam que ele passe horas tentando num ambiente pequeno:

- **O devcontainer do repositório**: depois do clone, o `agentd` lê o `.devcontainer/devcontainer.json` (ou `.devcontainer.json`) do projeto. Aqui ele é lido com tolerância: só contam `hostRequirements` e o pedido de Docker (as features `docker-in-docker` e `docker-outside-of-docker`, ou um `dockerComposeFile`). Se o repositório pede mais do que a sandbox tem, o contexto ganha um aviso com o que falta.
- **A troca no meio do trabalho**: `move_to_blueprint` suspende a sandbox, copia o workspace (commits e mudanças não enviadas) e o histórico do agente para uma sandbox do blueprint pedido e abre nela a sessão que continua a conversa. A tarefa e a issue passam a apontar para a nova, com um comentário que explica o motivo, e a anterior é apagada. Só vale para um blueprint com mais recursos, o que impede idas e voltas; se a troca falhar, a sandbox anterior volta a rodar e o agente é avisado.
- **A lembrança por repositório**: depois de uma troca, o modo automático daquele repositório passa a começar no blueprint maior, a menos que já houvesse uma escolha (da pessoa ou do agente, com `use_blueprint`).

Um blueprint salvo herda imagem, agente, recursos, instruções e script do blueprint de origem.

### Criado pelo agente

Numa sessão, a pessoa pede algo como "prepare este projeto e proponha um blueprint". O agente clona, instala, testa e chama `propose_blueprint` ([Platform MCP](05-adaptadores-e-contexto.md#platform-mcp)). A proposta aparece em Configurações > Blueprints, e o blueprint só é criado quando o dono da sandbox aprova.

- A cópia é do workspace **no momento da aprovação** e só inclui essa pasta. O que fica fora dela vai no script de preparação, que o agente também propõe; pacotes do sistema (apt) exigem uma imagem própria.
- A cópia é recusada se houver arquivos de credencial.

## Formato planejado

O esquema abaixo ainda **não** está implementado. Os destinos da internet ficam de fora dele de propósito: a [lista do blueprint](../operations/rede.md) mora no banco, onde o agente não a edita ([ADR 0029](../adr/0029-rede-por-blueprint.md)).

```yaml
apiVersion: remote-agents/v1
kind: Blueprint
metadata:
  name: node-20-linux
  version: 1.4.0
  description: Node.js 20 + pnpm + Claude Code
spec:
  os: linux                 # linux | windows | macos
  provider: k8s-sandbox     # k8s-sandbox | kubevirt | orchard
  image:
    source: devcontainer    # devcontainer | dockerfile | packer
    ref: harbor.interno/blueprints/node-20-linux:1.4.0
  clients:
    - id: claude-code
      version: "<versão fixada>"
  resources:
    cpu: "4"
    memory: 8Gi
    disk: 50Gi
  lifecycle:
    idleTimeout: 30m
    suspendedRetention: 7d
  warmPool:
    size: 3
  ports:
    - name: app
      port: 3000
      preview: true
```

## Origem das imagens

| Tipo | Ferramenta | Uso |
|---|---|---|
| Container Linux | `devcontainer.json` ou Dockerfile, build com BuildKit | Padrão para Linux |
| VM Windows | Packer → imagem para KubeVirt | Windows |
| VM macOS | Packer/Tart → imagem OCI | macOS |

Toda imagem leva:

- o `agentd` da versão compatível;
- os clients declarados, com versão fixada;
- certificados internos e configuração do mirror de pacotes.

## Pipeline de build

```mermaid
flowchart LR
    def[Dockerfile<br/>salvo na interface] --> build[Build]
    build --> sign[Assinatura<br/>do digest]
    sign --> scan[Verificação<br/>Trivy]
    scan -->|impedida| old[A anterior<br/>continua]
    scan -->|dentro da regra| test[Sandbox de teste,<br/>se ligada]
    test -->|passou| ready[Passa a valer]
    test -->|falhou| old
```

No Docker local, o próprio Docker constrói a imagem. No Kubernetes, um pod descartável na microVM constrói com o `dockerd` das sandboxes e envia ao registry do cluster, de onde os nós baixam ([ADR 0009](../adr/0009-registry-do-cluster-para-blueprints.md)). O que a verificação acha, as regras, as exceções e a assinatura: [segurança dos blueprints](../operations/seguranca-blueprints.md).

- A sandbox usa a imagem pelo digest, e a assinatura é conferida antes de criá-la. O chart pode fazer o cluster exigir o digest (`sandboxes.requireDigest`).
- Uma nova versão não substitui a anterior em sessões ativas; vale para as próximas.
- Com o [teste antes de publicar](../operations/manutencao-dos-blueprints.md) ligado, a versão, com ou sem Dockerfile, só vale depois de abrir uma sandbox descartável, terminar a preparação e passar nos comandos de `checks` ([ADR 0030](../adr/0030-manutencao-dos-blueprints.md)).
- As imagens em vigor são verificadas de novo toda semana. Quem edita o blueprint pode ligar a [atualização automática](../operations/manutencao-dos-blueprints.md#atualizar-automaticamente), que refaz a imagem numa data ou quando surge uma correção, e só publica o que passa no teste (ADR 0030).

## Blueprint configurado (snapshot do ambiente)

Inspirado no fluxo de "machine setup" do Devin: além da imagem base, um blueprint pode carregar um **ambiente já preparado**, para que a sessão comece pronta para trabalhar.

Camadas de um blueprint:

| Camada | Exemplo | Onde fica |
|---|---|---|
| Imagem base | SO, linguagens, ferramentas, clients, `agentd` | Imagem OCI (Harbor) |
| Repositórios | Repos clonados em `/workspace`, branches padrão | Snapshot do volume |
| Setup | Dependências instaladas, `.env` de desenvolvimento, bancos de teste, build inicial | Snapshot do volume + script versionado |
| Conhecimento | `CLAUDE.md`/`AGENTS.md` do ambiente, notas de como rodar e testar | Snapshot + Context Composer |

### Como um blueprint configurado é criado

1. O admin (ou dev autorizado) abre uma **sessão de configuração** a partir de uma imagem base.
2. No terminal (ou com a ajuda do próprio agente), clona os repositórios, instala dependências e valida que build e testes rodam.
3. Os passos ficam registrados num **script de setup** versionado (`setup.sh` ou lista de comandos), para que o blueprint possa ser reconstruído do zero.
4. "Salvar como blueprint" tira um **snapshot do volume** (CSI `VolumeSnapshot` no Kubernetes; snapshot de disco em VMs) e cria uma nova versão do blueprint.

### Como uma sessão usa o blueprint

- **Nova sessão** → o dev escolhe o blueprint (ex.: "API de pagamentos") → o workspace nasce de um clone do snapshot, com tudo pronto.
- Ao abrir a sessão, um passo opcional de **atualização rápida** (`git pull`, instalar dependências novas) roda antes de entregar o terminal.
- Snapshots envelhecem: o blueprint registra a data e pode ser reconstruído periodicamente pelo script de setup.

### Segurança

- O snapshot **não pode conter credenciais**: secrets entram na sessão pelo Secrets Service, nunca ficam gravados no volume. A sessão de configuração roda com uma checagem que bloqueia o "salvar" se encontrar arquivos de credencial conhecidos (`.env` com tokens, `~/.claude`, chaves SSH).
- Os PVCs `~/.agent-home` (configuração do client) e `~/.agent-login` (login) nunca entram no snapshot.

> **Implementado hoje (providers Docker e Kubernetes):** "Salvar como blueprint" no menu da sandbox copia o volume do workspace. A cópia é recusada se houver chaves SSH, `.netrc`, `.git-credentials`, credenciais da AWS ou do Claude Code, ou `.env`/`.npmrc` com valores sensíveis. É uma checagem de formatos conhecidos: não detecta segredos escritos em outros arquivos nem no histórico do git. Um token na configuração do git também a recusa. O workspace salvo pode ser [atualizado sozinho](../operations/manutencao-dos-blueprints.md#atualizar-o-workspace-salvo) (ADR 0043). Ainda não há script de setup versionado.

🔬 Spike: tempo de clone de snapshot com o CSI disponível e custo de armazenamento por versão.

## Docker na sandbox

Para subir stacks com `docker compose` ou construir imagens, o blueprint pede a feature oficial:

```json
"features": { "ghcr.io/devcontainers/features/docker-in-docker:2": {} }
```

- A plataforma não instala a feature: ela fornece um Docker só da sandbox, isolado na microVM ([ADR 0008](../adr/0008-docker-dentro-da-microvm.md)). Sem microVM (ex.: ambiente local), a sandbox é recusada com uma mensagem.
- Imagens e volumes do Docker sobrevivem à suspensão e são apagados com a sandbox. Eles **não** entram em "Salvar como blueprint".
- Metade da memória do blueprint vai para o agente e metade para o Docker. Sem valor definido, são 4 GB no total.
- A saída passa pelo proxy, já configurado nos builds e containers. Se um serviço chamar outro por HTTP, inclua o nome dele em `NO_PROXY` no compose.

## Navegador na sandbox

Com `"browser": true` em `customizations.remote-agents`, o agente ganha um navegador sem tela para ver e testar a aplicação. Ele vem de uma imagem à parte, que quem opera constrói e configura: [como usar](../operations/navegador.md).

## Warm pools

- Cada blueprint pode manter N sandboxes pré-iniciadas (`SandboxWarmPool` no Kubernetes).
- Ao criar a sessão, o Provisioner faz claim de uma sandbox pronta e só então injeta usuário, contexto e credenciais. **Nada específico de usuário entra numa sandbox do pool antes do claim.**
- Tamanho do pool configurável por horário (ex.: maior em horário comercial).

## Edição pela interface

Cada blueprint é um [`devcontainer.json`](https://containers.dev) e, se precisar, um `Dockerfile`, editados em Configurações > Blueprints.

- Salvar cria uma versão. Vale a mais recente que estiver pronta; se a imagem não construir, for [impedida por uma falha de segurança](../operations/seguranca-blueprints.md) ou não passar no [teste](../operations/manutencao-dos-blueprints.md), a anterior continua.
- O catálogo é editado por administradores; os demais, por quem os criou, ou por um maintainer, se for de um time e a regra `maintainersEdit` estiver ligada. Quem edita um blueprint executa scripts nas sandboxes de quem o usa.
- Quem vê um blueprint pode duplicá-lo. A cópia do que é de um time fica no mesmo time, assim como o blueprint salvo ou proposto a partir de uma sandbox que nasceu dele. Quem não é mais do time, ou cujo time foi apagado, ainda salva e duplica o que tem, mas a cópia fica só com a pessoa (ver [Papéis e times](04-seguranca.md#papéis-e-times)).
- `runArgs`, `mounts`, `privileged` e `initializeCommand` são recusados. De `features`, só a de Docker é aceita. O que não tem efeito vira aviso.
- O build usa a rede e o proxy das sandboxes. `ADD` e `COPY` de arquivos locais são recusados, e só administradores usam imagens fora das já liberadas.
- O agente lê com `read_blueprint` e sugere com `propose_blueprint_change`; a pessoa vê a diferença e aprova.

- Imagens que nenhum blueprint usa são apagadas a cada build e ao restaurar ou apagar. A de uma sandbox, mesmo suspensa, fica enquanto a sandbox existir; as que sobram depois aparecem na [limpeza das imagens](../operations/limpeza-de-imagens.md).
- Mudar a imagem base da plataforma não atualiza as já construídas: use "Construir de novo".
