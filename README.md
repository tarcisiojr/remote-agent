# Remote Agents

Plataforma para operar agentes de código (começando pelo Claude Code CLI) em ambientes remotos, pela web, sem ambiente de desenvolvimento na máquina do dev.

> Status: **Fase 0** (esqueleto funcional). Sem autenticação de usuário: rode apenas localmente.

## O que já funciona

- **Relay** (Go): recebe as conexões de saída dos `agentd` e liga terminais, comandos e anexos ao navegador.
- **agentd** (Go): roda na sandbox, gerencia sessões tmux (uma por agente), abre terminais e recebe anexos.
- **Interface web** (React + shadcn/ui): visão geral de todas as sessões com status e preview, foco num terminal, criar/encerrar sessões, anexar arquivos (colar, arrastar ou botão), atalhos de teclado e tema claro/escuro.
- **Ambiente local** em Docker Compose: Relay + duas sandboxes com o Claude Code instalado.

## Começando

Pré-requisitos e detalhes em [docs/development/ambiente-local.md](docs/development/ambiente-local.md).

```bash
make compose-up   # Relay + sandboxes (localhost:8080)
make web-dev      # interface em http://localhost:5173
make web-demo     # interface com dados de demonstração, sem Relay
make check        # toda a validação (Go + frontend)
make help         # lista os comandos
```

## Estrutura

```
cmd/            executáveis (relay, agentd)
internal/       protocolo, Relay e agentd
web/            interface (Vite + React + shadcn/ui)
deploy/         imagens e Docker Compose
docs/           arquitetura, ADRs e guias
PRODUCT.md      contexto de produto (usado pela skill impeccable)
DESIGN.md       sistema visual
```

## Documentação

- [Arquitetura e ADRs](docs/README.md)
- [Roadmap](docs/architecture/09-roadmap.md)
