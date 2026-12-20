# Remote Agents

Plataforma para operar agentes de código (começando pelo Claude Code CLI) em ambientes remotos, pela web, sem ambiente de desenvolvimento na máquina do dev.

> Status: **Fase 1 (MVP) funcionando no ambiente local**, com parte da Fase 2 (agentes autônomos e temas). Ainda não está pronta para produção: veja [o que falta](docs/architecture/09-roadmap.md#situação-atual).

## O que já funciona

- **Login por SSO (OIDC), e-mail e senha, Google ou outro provedor**, configuráveis pelo administrador, com papéis `admin` e `dev`. Localmente, um Keycloak com usuários de teste.
- **Sandboxes sob demanda** a partir de blueprints: criar, suspender, retomar e apagar, com workspace persistente e login do Claude Code feito uma única vez por usuário.
- **Blueprints salvos**: o workspace de uma sandbox pronta vira ponto de partida para a equipe, sem credenciais.
- **Várias sessões por sandbox**, com visão geral de status e preview, terminal, anexos (colar, arrastar ou botão) e atalhos de teclado. Cada sessão é o agente; não há shell para o usuário.
- **GitLab e GitHub** (inclusive instalações próprias): clone e push com a conta do usuário, sem o token entrar na sandbox, e abertura de MR ou PR draft.
- **Agentes autônomos**: uma issue com a label do gatilho abre uma sandbox, o agente implementa e abre o MR; comentários na issue ou no MR continuam o trabalho.
- **Segurança**: rede de sandboxes sem rota para fora, proxy de saída com allowlist, segredos no OpenBao e auditoria.
- **Temas da empresa** instaláveis em tempo de execução, com contraste AA verificado.

## Começando

Pré-requisitos e detalhes em [docs/development/ambiente-local.md](docs/development/ambiente-local.md).

```bash
make up           # sobe a plataforma no Docker (control plane em localhost:8090)
make web-dev      # interface em http://localhost:5173 (entre com admin/admin ou dev/dev)
make web-demo     # interface com dados de demonstração, sem backend
make check        # toda a validação (Go + frontend)
make help         # lista os comandos
```

## Estrutura

```
cmd/            executáveis (controlplane, relay, agentd, egress)
internal/       control plane, Relay, agentd, proxy de saída e protocolo
web/            interface (Vite + React + shadcn/ui)
deploy/         imagens, blueprints, Keycloak local e Docker Compose
docs/           arquitetura, ADRs e guias
PRODUCT.md      contexto de produto (usado pela skill impeccable)
DESIGN.md       sistema visual
```

## Documentação

- [Arquitetura e ADRs](docs/README.md)
- [Roadmap](docs/architecture/09-roadmap.md)
