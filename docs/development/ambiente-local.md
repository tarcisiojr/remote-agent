# Ambiente de desenvolvimento local (macOS)

Guia para rodar a plataforma localmente num Mac com Apple Silicon e Docker Desktop.

## Perfil local × produção

O Docker Desktop roda os containers numa VM Linux leve. Essa VM **não oferece virtualização aninhada para os containers**, então Kata Containers e KubeVirt não funcionam localmente. Por isso existe um **perfil `local`**:

| Item | Produção | Local |
|---|---|---|
| Execução | Kubernetes, clusters `control` + `exec` separados | Docker Compose; as sandboxes são containers criados pelo control plane |
| Isolamento das sandboxes | Kata (RuntimeClass) | `runc` comum, em rede interna sem rota para fora |
| Windows / macOS | KubeVirt / Orchard | Fora do escopo local |
| SSO | IdP corporativo | Keycloak no Compose, com usuários de teste |
| TLS | Certificados internos | HTTP em `localhost` |
| SCM | GitLab da empresa | gitlab.com, conta de testes |

O isolamento local é mais fraco: **não use repositórios ou credenciais sensíveis no ambiente local**.

## Pré-requisitos

| Ferramenta | Requisito |
|---|---|
| Docker | 28 ou mais novo, com Docker Compose: Docker Desktop ou Colima ([outros runtimes](#outros-runtimes-de-container)) |
| Node.js | 22.12 ou mais novo |
| Go | A versão do [`go.mod`](../../go.mod), para rodar os testes fora do container |
| git, make, openssl | As versões do macOS servem |

```bash
brew install go

# pnpm via corepack (vem com o Node)
corepack enable pnpm

# Só para testar a instalação no Kubernetes (make kube-check, ~6 GB livres no disco do Docker, kube-upgrade-check, que guarda duas versões das imagens e pede mais, ou kube-signatures-check, que não constrói nada)
brew install kind kubectl helm
```

| Ferramenta | Para quê |
|---|---|
| `go` | `agentd`, Relay e serviços do control plane |
| `kind` | Cluster Kubernetes local dentro do Docker |
| `helm` | Instalar a plataforma no cluster (`deploy/helm/remote-agents`) |
| `mkcert` | Certificados TLS locais confiáveis pelo navegador |
| `pnpm` | Gerenciador de pacotes do frontend |
| `tilt` (opcional) | Rebuild e redeploy automáticos no cluster a cada mudança |
| `k9s` (opcional) | Inspecionar o cluster pelo terminal |

### Configuração do Docker Desktop

Em **Settings → Resources**, reservar ao menos:

- **CPU:** 6
- **Memória:** 12 GB (cada sandbox de teste usa 1–2 GB; Postgres, NATS, Keycloak e OpenBao somam cerca de 2–3 GB)
- **Disco:** 100 GB

O Docker Desktop precisa estar **em execução** antes do `make up`.

### Outros runtimes de container

O control plane cria as sandboxes pela API do Docker e precisa de três coisas dela: construir imagens numa rede interna (a instalação de blueprints e agentes só sai pelo proxy de saída), montar uma imagem como volume só para leitura (os agentes cadastrados) e abrir o socket de dentro de um container.

- **Colima** funciona, e serve a quem não pode usar o Docker Desktop:

  ```bash
  brew install colima docker docker-compose
  colima start --cpu 6 --memory 12 --disk 100
  ```

  O Colima cria o contexto `colima` do Docker e o ativa. Para usá-lo só neste projeto, sem trocar o contexto da máquina, inicie com `--activate=false` e exporte `DOCKER_HOST=unix://$HOME/.colima/default/docker.sock` no terminal do `make up`.
- **Podman rootless não funciona**: o build pela API compatível ignora a rede interna e sai direto pela rede do host, a montagem de imagem só para leitura é recusada, e o SELinux da VM bloqueia o socket dentro do container.

### Rede corporativa com inspeção de TLS

Numa rede que troca os certificados dos sites pelos de uma CA da empresa, o `make up` falha ao baixar dependências (`x509: certificate signed by unknown authority`) e os agentes não conectam de dentro da sandbox (`SELF_SIGNED_CERT_IN_CHAIN`). Copie a CA, em PEM e com a extensão `.crt`, para `deploy/certs/` e rode `make up`: as imagens dos serviços e da sandbox passam a confiar nela ([detalhes](../../deploy/certs/README.md)). As sandboxes já criadas continuam com a imagem antiga.

O daemon do Docker também precisa da CA para baixar as imagens base. No Docker Desktop, ele usa as do macOS. No Colima, instale-a na VM:

```bash
colima ssh -- sudo tee /usr/local/share/ca-certificates/empresa.crt < deploy/certs/empresa.crt > /dev/null
colima ssh -- sudo update-ca-certificates
colima ssh -- sudo systemctl restart docker
```

## GitLab para testes

- Tenha uma conta no gitlab.com ou numa instância própria.
- Crie um **grupo de testes** com um ou dois repositórios de exemplo.
- Para testar, um **token pessoal** basta. Para as pessoas conectarem sem colar um, [cadastre a aplicação](../operations/conectar-por-oauth.md) do GitLab ou do GitHub: o retorno em `localhost` funciona nos dois.

## Subindo o ambiente

```bash
make up            # gera/completa deploy/compose/.env, constrói as imagens e sobe tudo; termina com a API pronta (make compose-up é o mesmo)
make web-dev       # interface em http://localhost:5173 (proxy /api → localhost:8090)
make logs          # logs dos serviços
make down          # para os serviços (os volumes são mantidos)
make sandboxes-rm  # remove os containers de sandbox
make web-demo      # só a interface, com dados fictícios (pare o web-dev antes)
make backup        # banco e cofre num pacote cifrado (ver ../operations/backup.md)
make observability-check  # confere as regras de alerta (ver ../operations/observabilidade.md)
make e2e           # testes de ponta a ponta, numa plataforma descartável à parte (ver testes-e2e.md)
```

Se a porta 5173 estiver ocupada, escolha outra com `WEB_PORT`: na linha de comando (`WEB_PORT=5273 make up` e `WEB_PORT=5273 make web-dev`) ou numa linha `WEB_PORT=5273` em `deploy/compose/.env`. O `make up` libera a origem nova no control plane e no Relay e recria o Keycloak com o endereço de retorno do login.

| Serviço | Endereço local | Observação |
|---|---|---|
| Interface | http://localhost:5173 | `make web-dev`; a porta muda com `WEB_PORT` |
| Control plane | http://localhost:8090 | única porta de entrada da interface |
| Keycloak | http://localhost:8081 | realm `remote-agents` |
| Preview das portas | http://`<sandbox>`-`<porta>`.preview.localhost:8090 | aberto pelo menu da sandbox, "Abrir no navegador" (ADR 0010) |
| Postgres | localhost:5432 | usado também pelos testes do `pgstore`; o esquema exige a versão 15 ou mais nova |
| Relay, egress, OpenBao | só na rede interna | |

### Usuários de teste

| Usuário | Senha | Papel |
|---|---|---|
| `admin` | `admin` | administrador: vê que as sandboxes existem (sem entrar nelas), times, temas e auditoria |
| `dev` | `dev` | desenvolvedor |

O realm fica em `deploy/compose/keycloak/realm.json` e é recriado quando o container do Keycloak é recriado. Para usar outro IdP, ajuste `CP_OIDC_ISSUER_URL`, `CP_OIDC_CLIENT_ID` e `OIDC_CLIENT_SECRET`; o papel de administrador vem da claim `roles` do ID token. `CP_AUTH_MODE=dev` dispensa o SSO e entra direto como administrador: nunca use fora da sua máquina.

### O que persiste

- **Login e histórico do Claude Code:** volume `ra-home-<usuário>`, compartilhado por todas as suas sandboxes. O login é feito uma vez.
- **Workspace:** volume `ra-ws-<sandbox>`, mantido ao suspender e removido ao apagar a sandbox.
- **Blueprints salvos:** volume `ra-tpl-<blueprint>`, com um sufixo depois de cada [atualização](../operations/manutencao-dos-blueprints.md#atualizar-o-workspace-salvo).
- **Ferramentas do projeto:** a imagem traz só o que serve a qualquer projeto
  (compilador C, Python, `jq`, `rg`) e o `mise`, com que o agente instala, sem
  root, as linguagens que o repositório declara. Elas e os caches ficam em
  `.git/remote-agents/tools`, no volume do workspace: sobrevivem à suspensão e vão
  junto no blueprint. Pacotes do sistema (apt) continuam no Dockerfile do blueprint.
- **Blueprint automático:** com **Automático**, a sandbox nasce do blueprint que o
  agente definiu para o repositório (`create_blueprint` ou `use_blueprint`) ou, sem
  um, do primeiro do catálogo. O que o agente cria sozinho só aparece para o dono
  da sandbox e só vale naquele repositório, porque ele pode ter lido conteúdo de
  terceiros; para a equipe, continua a proposta com aprovação. O workspace copiado
  é atualizado com `git fetch` e volta ao branch padrão quando a sandbox nasce.
- **Segredos:** o OpenBao local guarda os dados no volume `baodata` e destranca sozinho com a `OPENBAO_SEAL_KEY` do `deploy/compose/.env`. Se você perder o `.env`, os segredos não podem ser recuperados: apague o volume e salve-os de novo nas Configurações.

Sandboxes usam a imagem que existia quando foram criadas. Depois de mudar o `agentd` ou a imagem, rode `make up` e crie uma sandbox nova.

### Limites

Defina em `deploy/compose/.env` e rode `make up`:

- `CP_MAX_SANDBOXES_PER_USER` (padrão 5).
- `CP_IDLE_TIMEOUT` (padrão `0`, desligado; ex.: `4h`) é só o valor inicial: o administrador muda este e outros tempos em **Configurações → Tempos e limites**. Suspende sandboxes sem terminal aberto e sem atividade do agente; um comando rodando conta como atividade, mesmo sem escrever nada. Ao retomar, as sessões abertas com o agente do blueprint voltam com a mesma conversa; comandos que estavam rodando são interrompidos. Vale a conversa atual, mesmo depois de um `/clear` ou `/resume` dentro do agente.
- `CP_AUDIT_MIN_DAYS` (padrão 180) é o menor prazo, em dias, que a tela aceita para guardar a [auditoria](../operations/auditoria.md#por-quanto-tempo-guardar).
- `CP_RECORDINGS_MAX_MB` (padrão 10240) é quanto as [gravações de sessões](../operations/gravar-sessoes.md) de todos podem ocupar no banco, em MB; `0` não limita.
- `EGRESS_ALLOWED_CIDRS` (vazio) declara faixas internas a que um destino liberado por curinga também pode levar ([rede](../operations/rede.md#destinos-na-rede-interna)).
- `CP_WEBHOOK_ALLOWED_CIDRS` (vazio) libera redes internas para os [webhooks de saída](webhooks.md#destinos-internos). Para testar um receptor na sua máquina, use a rede em que o control plane o alcança.
- `CP_MCP_ALLOWED_CIDRS` (vazio) faz o mesmo para os [servidores MCP](../operations/servidores-mcp.md#servidores-internos).
- `CP_MCP_CLIENT_METADATA` (desligado) diz que a internet alcança a plataforma, para ela se apresentar por um documento aos [servidores de login](../operations/servidores-mcp.md#na-instalação). Na sua máquina, deixe desligado.

### Contas de código

Em **Configurações → Contas de código**, conecte as contas do GitLab e do GitHub que você usa, inclusive mais de uma no mesmo servidor. Quando há mais de uma, a plataforma escolhe pela URL do repositório:

1. a que tem o grupo do repositório em **Preferida em** (`acme/web` vale mais que `acme`);
2. sem nenhuma, a **Padrão** do servidor.

Se ainda houver dúvida, **Nova sandbox** e **Novo gatilho** pedem a escolha. O que foi criado continua com a mesma conta, mesmo que a padrão mude, e o que nasceu sem conta fica com a do primeiro uso; para trocar, use **Trocar conta de código** no menu da sandbox, ou o nome da conta na lista de gatilhos. Apagar uma conta mostra antes o que a usa.

### GitLab e automação

1. Em **Configurações → Contas de código**, conecte o GitLab com um token pessoal com o escopo `api` ou, se houver [aplicação cadastrada](../operations/conectar-por-oauth.md), autorizando na página dele.
2. Em **Configurações → Automação**, crie um gatilho e copie a URL e o token para o webhook do projeto (eventos de issues, comentários e merge requests). Quem põe a label ou comenta precisa ser o dono do gatilho ou alguém que ele liberou em **Quem aciona**. O agente age sempre com a conta do dono, então libere só quem poderia usá-la.
3. O gitlab.com e o github.com não alcançam `localhost`. Para receber webhooks reais é preciso um túnel para a porta 8090, com `CP_HOOK_BASE_URL` apontando para o endereço público. O túnel expõe o control plane à internet: use só durante o teste.

### GitHub

1. Em **Configurações → Contas de código**, conecte o GitHub com um token *fine-grained* que tenha acesso aos repositórios e as permissões `Contents`, `Pull requests` e `Issues` de leitura e escrita (`Issues` deixa o agente comentar, fechar e pôr labels na issue que o acionou). Para o agente alterar arquivos em `.github/workflows`, inclua `Workflows`. Para a [correção do CI](../operations/correcao-do-ci.md), inclua `Actions`, de leitura.
2. Para um GitHub Enterprise Server, informe o endereço dele (ex.: `https://git.empresa.com`) e libere o nome exato em `EGRESS_ALLOW`: por curinga, um endereço da rede interna [é recusado](../operations/rede.md#destinos-na-rede-interna). O endereço sugerido vem de `CP_GITHUB_URL`.
3. Crie uma sandbox com um repositório desse endereço. O botão da sessão passa a ser **Abrir PR**.

O PR abre sempre como draft. Se o plano do repositório não aceita drafts, o GitHub recusa e a interface mostra o motivo.

**Gatilhos:** crie em **Configurações → Automação** com a URL do repositório e siga as instruções para o webhook (qualquer content type; eventos *Issues*, *Issue comments*, *Pull requests* e *Pull request review comments*). Pôr a label na issue inicia a tarefa; comentar na issue, no PR ou numa linha do código continua o trabalho. Em **O que chega ao agente** dá para exigir uma marca no comentário ou entregar tudo, com o agente decidindo se responde. Se a sandbox foi apagada, um comentário ou a label posta de novo recomeça a tarefa. Para acionar e acompanhar pelo quadro, no GitHub e no GitLab, veja [Trabalhar pelo quadro](../operations/trabalhar-pelo-quadro.md). PRs vindos de forks são ignorados. O secret é derivado da `AGENT_KEY`: se ela mudar, copie o novo secret em **URL e secret**, na lista de gatilhos, e cole no GitHub.

### O token fica fora da sandbox

A sandbox não recebe o token do GitLab nem do GitHub. O `git` dela passa pela plataforma, que acrescenta a credencial:

| Repositório | `git` na sandbox |
|---|---|
| O da sandbox | lê e publica com a conta de código dela |
| Outro do mesmo servidor | só leitura, e só se for público |
| De outro servidor | vai direto, sem credencial |

- Para abrir o MR ou PR, o agente usa a ferramenta `open_merge_request`; `glab` e `gh` não têm credencial e o `glab` saiu da imagem.
- Dependências privadas em outros repositórios e o Git LFS não funcionam por esse caminho. Se precisar, guarde em **Variáveis** um token próprio, restrito a eles: esse valor fica visível na sandbox.
- A conta é consultada a cada operação: trocar ou revogar o token vale na hora. O `git` de uma sandbox criada sem nenhuma conta do servidor dela não passa a usar a que você conectar depois: crie outra.
- Imagens de blueprint próprias precisam ser construídas de novo para ter o `agentd` que conhece esse caminho.

### Atenção: acesso ao Docker

O control plane local cria as sandboxes pelo socket do Docker e roda como root no container, o que equivale a acesso total à máquina. Isso vale **apenas** para o ambiente local; em produção o provider será Kubernetes, com permissões mínimas.

### Gatilhos do Grafana, do Datadog e de outras ferramentas

Em **Configurações → Automação → Novo gatilho**, escolha quem envia os eventos. A tela mostra o que colar em cada ferramenta. Para testar sem nenhuma delas, crie um gatilho de **Outra ferramenta** e rode o comando `curl` que aparece em **URL e token**. O token é aceito em `Authorization: Bearer`, como senha do Basic, em `X-Webhook-Token` ou como chave da assinatura `X-Hub-Signature-256`.
