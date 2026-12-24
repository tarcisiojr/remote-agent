<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img src="docs/assets/logo-light.svg" alt="Remote Agents" height="48">
  </picture>
</h1>

[English](README.md) · **Português (Brasil)**

Rode agentes de código em ambientes remotos isolados e opere-os pelo navegador. O Remote Agents é uma plataforma para instalar na própria infraestrutura, começando pelo Claude Code CLI, para equipes que querem trabalhar com agentes sem um ambiente de desenvolvimento na máquina de cada pessoa.

> **Status:** o MVP funciona no ambiente local, com parte da fase seguinte (agentes autônomos e temas). **Ainda não está pronto para produção**: veja [o que falta](docs/architecture/09-roadmap.md#situação-atual).

[Recursos](#recursos) · [Como funciona](#como-funciona) · [Começando](#começando) · [Segurança](#segurança) · [Como contribuir](#como-contribuir) · [Documentação](#documentação) · [Licença](#licença)

## Recursos

- **Sandboxes sob demanda.** Crie, suspenda, retome e apague ambientes a partir de blueprints. O workspace é persistente, e cada usuário faz login no Claude Code uma única vez.
- **Blueprints salvos.** O workspace de uma sandbox pronta vira ponto de partida para a equipe, sem credenciais.
- **Várias sessões por sandbox.** Visão geral de status com preview, terminal completo, anexos (colar, arrastar ou botão) e atalhos de teclado. Fechar o navegador não interrompe o agente.
- **GitLab e GitHub**, inclusive instalações próprias. O agente clona, faz push e abre MR ou PR em rascunho com a conta do usuário, sem o token entrar na sandbox.
- **Agentes autônomos.** Ponha uma label na issue, e um agente a implementa e abre o MR. Comentários na issue ou no MR continuam o trabalho. Grafana, Datadog e qualquer ferramenta com webhook também podem iniciar tarefas.
- **Login flexível.** SSO (OIDC), e-mail e senha, Google ou outros provedores, configurados pelo administrador, com papéis `admin` e `dev`.
- **Temas da empresa.** Instaláveis em tempo de execução, com contraste AA verificado.

## Como funciona

```mermaid
flowchart LR
    browser([Navegador])
    scm[GitLab / GitHub]
    net[Domínios liberados<br/>APIs de LLM, registros de pacotes]

    subgraph platform[Plataforma]
        cp[Control plane]
        relay[Relay]
        egress[Proxy de saída]
        data[(Postgres · OpenBao)]
    end

    subgraph sandbox[Sandbox]
        agentd[agentd]
        agent[Claude Code no tmux]
    end

    browser <-->|interface, terminal| cp
    cp <--> relay
    cp --- data
    agentd ==>|conexão de saída| relay
    agentd --- agent
    agent -->|todo tráfego externo| egress --> net
    scm -->|webhooks| cp
    cp -->|git, MRs e PRs| scm
```

1. Você cria uma sandbox a partir de um **blueprint**, com um repositório se quiser. O **control plane** a inicia no Docker (local) ou no Kubernetes.
2. O **`agentd`**, daemon dentro da sandbox, conecta-se de dentro para fora ao **Relay**. A sandbox não abre portas de entrada.
3. Cada sessão é o próprio agente rodando no `tmux`, transmitido para o navegador. Ele continua trabalhando quando você se desconecta.
4. As operações de git no repositório da sandbox passam pela plataforma, que acrescenta a sua credencial fora da sandbox.
5. O resultado vira um MR ou PR em **rascunho**, para uma pessoa revisar.

Nas tarefas autônomas, um webhook substitui o passo 1, e os comentários da revisão voltam para a mesma sessão.

## Começando

### Conhecer a interface

Usa dados de demonstração e só precisa do Node.js 22.12+ e do [pnpm](https://pnpm.io):

```bash
pnpm --dir web install
make web-demo     # http://localhost:5173
```

### Rodar a plataforma completa

Requer Docker, Node.js 22.12+ e pnpm. O [guia do ambiente local](docs/development/ambiente-local.md) foi escrito para macOS com Docker Desktop e traz os recursos recomendados (6 CPUs, 12 GB de memória).

```bash
pnpm --dir web install
make up           # gera os segredos locais, constrói as imagens e sobe os serviços
make web-dev      # http://localhost:5173
```

Entre com `admin` / `admin` ou `dev` / `dev`. Depois, conecte sua conta do GitLab ou do GitHub nas configurações, crie uma sandbox e faça login no Claude Code dentro da sessão, com a sua própria conta ou API key.

> O ambiente local usa containers comuns e dá ao control plane acesso ao socket do Docker. Não use nele repositórios ou credenciais sensíveis.

| Comando | O que faz |
|---|---|
| `make logs` | Acompanha os logs dos serviços |
| `make down` | Para a plataforma e mantém os volumes |
| `make sandboxes-rm` | Remove os containers de sandbox |
| `make help` | Lista todos os comandos |

### Instalar no Kubernetes

Cada versão publica um chart Helm e imagens para mais de uma arquitetura, assinados e com SBOM; o [guia de versões](docs/operations/versoes.md) explica como instalar, conferir, atualizar e voltar atrás. As imagens dos agentes, como a do Claude Code, nunca são publicadas: você constrói as suas. Leia antes o [guia de implantação](docs/architecture/08-implantacao.md#instalação-com-helm): ele lista os pré-requisitos e as configurações do cluster de que o isolamento depende, como o Kata Containers e o plugin de rede.

## Segurança

Agentes leem conteúdo não confiável e executam comandos. Por isso, a plataforma parte do princípio de que um agente pode ser manipulado e limita o que ele alcança:

- **Rede:** as sandboxes não têm rota direta para fora. O tráfego externo passa por um proxy com lista de domínios liberados.
- **Isolamento:** no Kubernetes, as sandboxes podem rodar em microVMs com Kata Containers. Sem um runtime de microVM, elas dividem o kernel com o nó.
- **Segredos:** ficam no OpenBao. Os tokens de git não entram na sandbox, mas as variáveis de ambiente que você define ficam visíveis nela.
- **Revisão e auditoria:** os agentes abrem MRs em rascunho, e a plataforma registra as ações relevantes.

Alguns riscos continuam em aberto, como a saída de dados por domínios liberados que aceitam envio. O [documento de segurança](docs/architecture/04-seguranca.md) descreve o modelo de ameaças, os controles e os limites conhecidos.

## Como contribuir

Issues e pull requests são bem-vindos. Para mudanças maiores, abra antes uma issue para combinar o caminho.

1. Crie um branch a partir de `main`; não faça push direto nela.
2. Faça a mudança, com testes para o comportamento novo.
3. Rode as verificações do que você mudou:

   | Comando | O que verifica |
   |---|---|
   | `make go-check` | Formatação, vet, testes do Go com o race detector e o mínimo de 95% de cobertura (requer Go, na versão do [`go.mod`](go.mod), e um compilador C) |
   | `make web-check` | Lint, tipos, testes com cobertura e build do frontend |
   | `make check` | Os dois anteriores |
   | `make e2e` | A plataforma de ponta a ponta, numa cópia descartável e com um navegador de verdade (requer Docker, Go, Node.js 22.18+ e pnpm) |
   | `make backup-check` | Backup de uma plataforma descartável restaurado em outra, e os casos de falha (requer o mesmo que o `make e2e`) |
   | `make kube-check` | O chart Helm, num cluster kind descartável |
   | `make kube-upgrade-check` | A atualização da última versão publicada, num cluster kind descartável |
   | `make kube-standby-check` | A reserva do control plane e a do Relay assumindo, num cluster kind descartável de dois nós |
   | `make migrations-check` | Se nenhuma migração do banco já presente na `main` mudou (requer Python 3) |
   | `make vm-check` | Os scripts da VM de teste, com comandos simulados |
   | `make deps-check` | Vulnerabilidades conhecidas, e com correção, nas dependências do Go e da web (requer Docker) |
   | `make workflows-check` | Os workflows do GitHub (requer Docker) |
   | `make release-check` | O ensaio de uma versão, sem publicar (requer Docker com buildx, Helm, oras e Python 3.11+) |

   Com a plataforma de pé (`make up`), o `make go-check` também testa contra o Postgres local.
4. Se a mudança for visível a quem usa, acrescente-a em `Não lançado` no [CHANGELOG](CHANGELOG.md).
5. Faça commits pequenos, no estilo do histórico: `tipo(escopo): descrição`, por exemplo `feat(ui): …` ou `fix(sandbox): …`.
6. Abra um pull request explicando o que mudou e por quê.

Comentários no código, mensagens de commit e a documentação detalhada são em português brasileiro. Ao mudar este README, atualize também o [README.md](README.md). Registre decisões de arquitetura como ADRs, usando o [modelo](docs/adr/template.md), e leia o [DESIGN.md](DESIGN.md) antes de mudar a interface.

Nunca faça commit de segredos. Os locais ficam em `deploy/compose/.env`, que o Git ignora.

### Estrutura do projeto

```
cmd/            executáveis (controlplane, relay, agentd, egress)
internal/       control plane, Relay, agentd, proxy de saída e protocolo
web/            interface (Vite + React + shadcn/ui)
deploy/         imagens, blueprints, Docker Compose, chart Helm e VM de teste
docs/           arquitetura, ADRs e guias
PRODUCT.md      contexto de produto
DESIGN.md       sistema visual
```

## Documentação

Os documentos de arquitetura descrevem o desenho-alvo; o roadmap mostra o que já está implementado.

- [Visão geral e glossário](docs/architecture/01-visao-geral.md)
- [Componentes](docs/architecture/02-componentes.md) e [fluxos](docs/architecture/03-fluxos.md)
- [Segurança](docs/architecture/04-seguranca.md)
- [Blueprints](docs/architecture/06-blueprints.md)
- [Implantação](docs/architecture/08-implantacao.md)
- [Versões: instalar, conferir, atualizar](docs/operations/versoes.md) e [changelog](CHANGELOG.md)
- [Roadmap e situação atual](docs/architecture/09-roadmap.md)
- [Ambiente local, GitLab, GitHub e automação](docs/development/ambiente-local.md)
- [Índice completo, com os ADRs](docs/README.md)

## Licença

O Remote Agents é distribuído sob a [Licença Apache 2.0](LICENSE). Salvo indicação em contrário, as contribuições enviadas ao projeto ficam sob a mesma licença.

A licença cobre o código deste repositório. O Claude Code e as outras ferramentas de terceiros que ele usa têm termos próprios.
