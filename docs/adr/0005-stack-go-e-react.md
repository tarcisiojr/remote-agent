# 0005 — Go no backend e no `agentd`, React + TypeScript no frontend

- **Status:** Proposto
- **Data:** 2026-12-19

## Contexto

O `agentd` precisa ser um binário único para três SOs, com bom suporte a PTY e concorrência. O Provisioner conversa com Kubernetes (CRDs, controllers).

## Decisão

- **Go** para `agentd`, Relay, Provisioner e serviços do control plane.
- **React + TypeScript (strict)** com Vite no frontend.

## Alternativas consideradas

- **Python/FastAPI no control plane:** produtivo, mas adiciona uma segunda linguagem de backend; o `agentd` continuaria em Go.
- **Node/TypeScript no backend:** uma linguagem só no projeto, mas pior para o `agentd` multiplataforma e para controllers Kubernetes.
- **Rust no `agentd`:** ótimo binário, curva de aprendizado maior para a equipe.

## Consequências

- Uma linguagem de backend; ecossistema Kubernetes nativo (client-go, controller-runtime).
- Contratos entre frontend e backend via OpenAPI, com tipos gerados para o TypeScript.
