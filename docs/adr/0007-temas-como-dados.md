# 0007 — Temas instaláveis como dados

- **Status:** Aceito
- **Data:** 2026-12-19

## Contexto

A empresa precisa aplicar a própria identidade visual (cores, fontes, logos, nome do produto). Permitir CSS ou JS arbitrário abre risco de CSS injection, phishing e XSS.

## Decisão

- Tema é um **pacote de dados**: manifesto no formato `registry:theme` do shadcn, com extensão `x-platform` (marca, fontes, cores do terminal e do diff) e assets embutidos.
- Instalação em tempo de execução pela administração, sem rebuild, pelo **Theme Service**, que valida tokens e valores por tipo, rejeita CSS livre, scripts e SVG não sanitizado, e gera o CSS servido em `/v1/themes/active.css`.
- Checagem automática de contraste WCAG AA na instalação.
- Versionamento, prévia, ativação por org ou time e rollback.

## Alternativas consideradas

- **Tema em tempo de build:** exige deploy para cada mudança.
- **CSS customizado livre:** flexível, mas inseguro.

## Consequências

- O frontend nunca pode usar valores visuais fixos.
- Customizações fora dos tokens exigem evoluir o esquema do tema.
