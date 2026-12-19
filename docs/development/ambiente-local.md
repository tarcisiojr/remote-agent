# Ambiente de desenvolvimento local (macOS)

Guia para rodar a plataforma localmente num Mac com Apple Silicon e Docker Desktop.

## Perfil local × produção

O Docker Desktop roda os containers numa VM Linux leve. Essa VM **não oferece virtualização aninhada para os containers**, então Kata Containers e KubeVirt não funcionam localmente. Por isso existe um **perfil `local`**:

| Item | Produção | Local |
|---|---|---|
| Cluster | `control` + `exec` separados | Um cluster **kind**, com namespaces `ra-control` e `ra-exec` |
| Isolamento das sandboxes | Kata (RuntimeClass) | `runc` comum (RuntimeClass configurável; gVisor opcional) |
| Windows / macOS | KubeVirt / Orchard | Fora do escopo local |
| SSO | IdP corporativo | Keycloak no cluster, com usuários de teste |
| TLS | Certificados internos | `mkcert` (CA local) |
| SCM | GitLab da empresa | gitlab.com, conta de testes |

O isolamento local é mais fraco: **não use repositórios ou credenciais sensíveis no ambiente local**.

## Pré-requisitos

### Já disponíveis nesta máquina (verificado em 2026-12-19)

| Ferramenta | Versão |
|---|---|
| macOS | 27.0.1, Apple M4 Pro, 24 GB |
| Docker Desktop | Docker 29.4.3 |
| kubectl | 1.32.3 |
| Node.js / npm | 22.22.1 / 10.9.4 |
| git | 2.54.0 |
| glab | 1.124.0 (autenticado em gitlab.com) |
| tmux | 3.6a |
| make, jq, openssl, Homebrew | ok |

### A instalar

```bash
# Obrigatórios
brew install go kind helm mkcert

# pnpm via corepack (vem com o Node)
corepack enable pnpm

# Opcionais, recomendados para o ciclo de desenvolvimento
brew install tilt k9s
```

| Ferramenta | Para quê |
|---|---|
| `go` | `agentd`, Relay e serviços do control plane |
| `kind` | Cluster Kubernetes local dentro do Docker |
| `helm` | Instalar dependências no cluster (Postgres, NATS, OpenBao, Keycloak...) |
| `mkcert` | Certificados TLS locais confiáveis pelo navegador |
| `pnpm` | Gerenciador de pacotes do frontend |
| `tilt` (opcional) | Rebuild e redeploy automáticos no cluster a cada mudança |
| `k9s` (opcional) | Inspecionar o cluster pelo terminal |

### Configuração do Docker Desktop

Em **Settings → Resources**, reservar ao menos:

- **CPU:** 6
- **Memória:** 12 GB (cada sandbox de teste usa 1–2 GB; Postgres, NATS, Keycloak e OpenBao somam cerca de 2–3 GB)
- **Disco:** 100 GB

O Docker Desktop precisa estar **em execução** antes de criar o cluster.

## GitLab para testes

- Conta em gitlab.com já autenticada no `glab`.
- Criar um **grupo de testes** com um ou dois repositórios de exemplo.
- Para a plataforma, será criada uma **aplicação OAuth** no GitLab (login e autorização do usuário) e usados **tokens de curta duração** por projeto para o agente, conforme a [ADR 0004](../adr/0004-credenciais-e-licencas.md). As instruções detalhadas entram aqui quando o conector for implementado.

## Subindo o ambiente (Fase 0: Docker Compose)

```bash
make compose-up    # gera deploy/compose/.env (token dos agentes) e sobe Relay + sbx-api + sbx-web
make web-dev       # interface em http://localhost:5173 (proxy /api → localhost:8080)
make compose-logs  # logs do Relay e das sandboxes
make compose-down  # para tudo (os volumes com o home de cada sandbox são mantidos)
```

- As sessões novas já abrem o Claude Code (`AGENTD_SESSION_INIT=claude`). No primeiro uso de cada sandbox, ele pede tema e login com a sua conta (pessoal ou Enterprise).
- O login e o histórico ficam no volume do home da sandbox (`sbx-api-home`, `sbx-web-home`) e sobrevivem a `compose-down`/`compose-up`.
- **Reconstruir as imagens (`make compose-up` após mudar o `agentd`) recria os containers e encerra as sessões abertas.** Os arquivos do workspace e o login continuam no volume.
- Sem Relay, `make web-demo` mostra a interface com dados fictícios.

O cluster kind (`make dev-up`) entra na Fase 1, junto com o provider Kubernetes.
