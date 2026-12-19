# 0006 — shadcn/ui e validação com impeccable

- **Status:** Aceito
- **Data:** 2026-12-19

## Contexto

A UI terá telas específicas (timeline de agente, terminal, diff) e precisa aceitar temas da empresa. Precisamos de componentes acessíveis e totalmente customizáveis.

## Decisão

- **shadcn/ui** sobre **Base UI** (primitiva padrão do shadcn desde jul/2026) com **Tailwind CSS v4**.
- Componentes copiados para o repositório e customizados livremente.
- Todo visual via tokens (CSS variables); nenhuma cor, fonte ou raio fixo no código.
- **Toda tela ou componente é validado com a skill impeccable** antes de ser considerado pronto.

## Alternativas consideradas

- **Mantine / MUI:** completas, mas mais difíceis de customizar a fundo.
- **Ant Design:** visual muito genérico e pesado.
- **Radix como primitiva:** compatível com o shadcn; usar `npx shadcn init -b radix` se alguma dependência exigir.

## Consequências

- Os componentes passam a ser código nosso (manutenção nossa).
- Temas funcionam por troca de tokens ([ADR 0007](0007-temas-como-dados.md)).
- Revisão de UI inclui a validação com impeccable.
