# 06 — Blueprints

Blueprint é a definição versionada de um ambiente. Serve para não construir o ambiente do zero a cada sessão.

## Formato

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
  network:
    egressAllowlist:
      - llm-anthropic
      - gitlab-interno
      - nexus-interno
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
    def[Definição do blueprint<br/>em git] --> build[Image Builder<br/>BuildKit / Packer]
    build --> scan[Scan<br/>Trivy]
    scan -->|aprovado| sign[Assinatura<br/>cosign]
    scan -->|vulnerabilidade crítica| fail[Build falha]
    sign --> reg[(Harbor)]
    reg --> pool[Warm pool]
```

- O cluster de execução só aceita imagens assinadas (política de admissão).
- Uma nova versão não substitui a anterior em sessões ativas; vale para as próximas.
- Rebuild periódico para receber atualizações de segurança.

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
- O PVC `~/.agent-home` do usuário (login do client) nunca entra no snapshot.

> **Implementado hoje (providers Docker e Kubernetes):** "Salvar como blueprint" no menu da sandbox copia o volume do workspace. A cópia é recusada se houver chaves SSH, `.netrc`, `.git-credentials`, credenciais da AWS ou do Claude Code, ou `.env`/`.npmrc` com valores sensíveis. É uma checagem de formatos conhecidos: não detecta segredos escritos em outros arquivos nem no histórico do git. Ainda não há script de setup versionado nem atualização automática.

🔬 Spike: tempo de clone de snapshot com o CSI disponível e custo de armazenamento por versão.

## Warm pools

- Cada blueprint pode manter N sandboxes pré-iniciadas (`SandboxWarmPool` no Kubernetes).
- Ao criar a sessão, o Provisioner faz claim de uma sandbox pronta e só então injeta usuário, contexto e credenciais. **Nada específico de usuário entra numa sandbox do pool antes do claim.**
- Tamanho do pool configurável por horário (ex.: maior em horário comercial).
