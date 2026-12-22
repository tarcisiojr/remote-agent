# Exemplos de webhooks

Programas que recebem os [webhooks da plataforma](../../docs/development/webhooks.md). Cada um confere a assinatura e o horário, trata cada evento uma vez e responde na hora. Nenhum tem dependência, e todos são executados nos testes contra entregas de verdade.

| Arquivo | O que faz |
|---|---|
| [`receptor.go`](receptor.go) | Receptor em Go |
| [`receptor.mjs`](receptor.mjs) | Receptor em Node |
| [`receptor.py`](receptor.py) | Receptor em Python |
| [`conferir.sh`](conferir.sh) | Confere um evento já recebido, com o `openssl` |
| [`chat.mjs`](chat.mjs) | Avisa num canal de chat que um agente precisa de alguém |
| [`pipeline.py`](pipeline.py) | Dispara uma pipeline do GitLab quando um agente abre um merge request |

Os receptores ouvem em `127.0.0.1:8000` (troque com `ADDR`). A plataforma só entrega em `https`: ponha na frente o seu proxy com TLS.
