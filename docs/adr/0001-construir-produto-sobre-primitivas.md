# 0001 — Construir o produto sobre primitivas prontas

- **Status:** Proposto
- **Data:** 2026-12-19

## Contexto

Existem plataformas prontas que cobrem parte do problema: Coder (workspaces + Tasks com Claude Code), Ambient Code Platform (Claude Code em Kubernetes), os *self-hosted environments* do próprio Claude Code (apenas Team/Enterprise, apenas GitHub, um só client), AstraBox, Netclode, entre outras.

Os diferenciais do projeto são: vários clients, GitLab, Windows e macOS, injeção de contexto da empresa, fluxo de revisão por MR, temas e um modelo de segurança para rede interna.

## Decisão

Construir a **camada de produto** (control plane, `agentd`, Relay, adaptadores, Context Composer, UI) e usar **primitivas prontas** para a infraestrutura pesada: Kubernetes, `agent-sandbox`, Kata, KubeVirt, Orchard, OpenBao, Keycloak, NATS, Postgres, Harbor.

A interface `ComputeProvider` mantém aberta a possibilidade de usar o Coder como provider no futuro.

## Alternativas consideradas

- **Construir sobre o Coder:** chega a uma demo muito mais rápido e já tem templates para três SOs, túnel e terminal web. Descartado como base porque a UI é centrada em workspace/IDE, o Tasks entrou em suporte estendido (ESR) com o substituto tendendo a recursos pagos, a licença é AGPL e os conceitos dele vazariam para o nosso modelo. Recomendado um spike curto para reaproveitar ideias.
- **Self-hosted environments do Claude Code:** só Team/Enterprise, só GitHub, um só client, UI no claude.ai. Não atende aos requisitos.
- **Tudo do zero, inclusive isolamento e orquestração:** caro e arriscado em segurança.

## Consequências

- Mais código próprio para manter na camada de produto.
- Controle total sobre segurança, UX e abstração de clients.
- A equipe precisa operar Kubernetes e os componentes de infraestrutura.
