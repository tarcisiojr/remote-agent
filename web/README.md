# Interface web do Remote Agents

React, TypeScript, Vite, Tailwind e [shadcn/ui](https://ui.shadcn.com). Os comandos abaixo são da raiz do repositório.

| Comando | O que faz |
|---|---|
| `make web-dev` | Interface em <http://localhost:5173>, ligada ao control plane local (`make up`) |
| `make web-demo` | O mesmo, com dados de demonstração e sem backend |
| `make web-check` | Lint, tipos, testes com cobertura e build |

Na primeira vez, instale as dependências com `pnpm --dir web install`.

## Onde fica cada coisa

| Pasta | Conteúdo |
|---|---|
| `src/features` | Telas, uma pasta por área |
| `src/lib` | Lógica sem tela; `src/lib/api` fala com o control plane |
| `src/components` | Componentes comuns; `ui` vem do shadcn/ui |
| `src/test` | Preparação e ajudantes dos testes |

As convenções estão em [Organização do código](../docs/development/organizacao-do-codigo.md#interface-web), e as de visual, em [Frontend e temas](../docs/architecture/07-frontend-e-temas.md).

## Componentes do shadcn/ui

```bash
cd web && pnpm dlx shadcn@latest add button
```

As cores saem sempre dos tokens do tema, nunca de valores fixos.

## Cobertura

A lógica (`.ts`) tem meta de 90%. As telas (`.tsx`) têm um piso próprio em `vitest.config.ts`: ao testar mais uma, suba-o.
