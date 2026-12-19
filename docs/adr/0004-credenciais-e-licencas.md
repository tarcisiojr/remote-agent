# 0004 — Credenciais de curta duração e licença do próprio usuário

- **Status:** Proposto
- **Data:** 2026-12-19

## Contexto

A plataforma não terá licença global de LLM. Os termos do Claude Code (página *Legal and compliance*, consultada em 2026-12-19) permitem que uma plataforma hospede o binário oficial sem modificação, desde que cada usuário autentique com a própria credencial e que a plataforma não colete, armazene nem intermedeie credenciais ou tokens de sessão do Claude.ai. A empresa pode fornecer API keys para os próprios funcionários.

## Decisão

- **Login por assinatura** acontece dentro da sessão, pelo fluxo do provedor. A credencial fica no PVC do usuário; a plataforma não a lê nem armazena. **Assento corporativo (Team/Enterprise) e conta pessoal são igualmente suportados**: a plataforma não impõe limitação de tipo de conta (decisão de 2026-12-19). Uma política opcional por organização pode, no futuro, restringir isso, mas vem desligada.
- **API keys e credenciais de provedor de nuvem** (do usuário ou da empresa) ficam no OpenBao e são as únicas usadas em modo tarefa headless.
- **Credenciais de git** são tokens de curta duração e escopo mínimo, sem permissão de merge; no futuro, injetadas pelo Egress Proxy sem entrar na sandbox.
- A plataforma **não** guarda `claude setup-token` de usuários.

## Alternativas consideradas

- **Guardar o token de assinatura de cada usuário:** conflita com os termos da Anthropic.
- **Licença global da plataforma:** fora do escopo atual; pode ser reavaliada.

## Consequências

- Tarefas disparadas por webhook exigem API key ou provedor de nuvem.
- A política pode mudar: revisar os termos periodicamente e confirmar com o jurídico antes do uso em escala.
