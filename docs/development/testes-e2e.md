# Testes e2e

`make e2e` sobe uma plataforma descartável, roda os cenários de `e2e/tests` num Chromium e apaga tudo no fim, também em falha e em Ctrl+C. Os cenários passam por interface, API, Relay, sandbox e terminal de verdade. Não usam LLM nem token de ninguém, e a plataforma só fala com o que ela mesma subiu; a internet é usada apenas para baixar dependências, imagens e o navegador.

Requer Docker (não Podman), Go, pnpm e Node.js 22.18+ (ou 24). A primeira execução constrói a base da imagem da sandbox e leva alguns minutos; as seguintes, cerca de um.

```bash
make e2e                          # tudo
make e2e ARGS="-g anexa"          # só os cenários com "anexa" no nome
make e2e ARGS="tests/login.spec.ts"
E2E_KEEP=1 make e2e               # deixa a plataforma no ar até o Ctrl+C
```

## Quando falha

O endereço da pasta aparece no fim: `e2e/.run/<execução>/report`, ignorada pelo git. Ela tem o relatório (`html/`), o print e o trace de cada falha (`testes/`), os logs dos serviços e das sandboxes (`logs/`) e os das construções. No CI, a pasta é o artefato `e2e`. Para ver um trace:

```bash
pnpm --dir e2e exec playwright show-trace <caminho do trace.zip>
```

Um teste não é repetido quando falha: uma falha intermitente é um defeito, do teste ou da plataforma. Para procurá-la, veja [Testes instáveis](testes-instaveis.md).

**`ERR_NETWORK_CHANGED`, ou um clique que não faz nada, no Linux:** o Chrome cancela o que está conectando quando a máquina ganha um endereço, e cada contêiner novo traz um IPv6. O CI o desliga nas interfaces novas; na sua máquina, `sudo sysctl -w net.ipv6.conf.default.disable_ipv6=1` faz o mesmo até reiniciar. No Mac não acontece: o Docker roda numa VM.

## O que é simulado

| Peça | No lugar de | Onde |
|---|---|---|
| Agente `eco` | Claude Code e os outros | `e2e/platform/eco.sh`, cadastrado e instalado pela API como qualquer agente. Commita, envia, pergunta e abre MR pelos mesmos caminhos de um de verdade. Um comando escrito como `[eco: comando]` na issue ou num comentário também vale |
| `git.example.com` | GitLab | `e2e/platform/scm.py`: a parte da API que os cenários usam e os repositórios git, como `acme/api` e `ana/site`. Cada `token-<usuário>` é uma conta |
| `github.example.com` | GitHub Enterprise Server | o mesmo `scm.py` |
| A rede da empresa | o caminho do proxy de saída até um git interno | `e2e/platform/rede_interna.py`: o proxy alcança os dois acima por um endereço fora das redes dele, que ele sempre recusa. `interno.example.com` está liberado e aponta para o banco, para a recusa |
| Quadros, issues e webhooks dos dois | GitLab e GitHub Projects | `e2e/platform/quadros.py`. As pessoas agem por `support/board.ts`, e tudo que muda uma issue gera o webhook, também quando quem mudou foi a plataforma |
| MRs e PRs em revisão | GitLab e GitHub | `e2e/platform/revisoes.py`. As pessoas agem por `support/review.ts`. Uma escrita que não seja um comentário é recusada e fica registrada |
| CI dos MRs e PRs das tarefas | GitLab CI e GitHub Actions | `e2e/platform/pipelines.py`. O cenário diz como cada pipeline termina e o log de cada job, por `support/pipeline.ts` |
| Claude Code | o Claude Code de verdade | `e2e/platform/claude.sh`: guarda a conversa e a mostra ao ser retomado, e emite os avisos (hooks) que o `agentd` pede: abriu, recebeu uma instrução, pede permissão (`pedir`) e terminou, com uma resposta (`contar TEXTO`) ou sem. Vem desligado; o cenário que precisa dele o homologa |
| `git.example.com/idp/…` | Um provedor de login OpenID Connect | `e2e/platform/identidades.py`. O cenário cria o dele e entra por `support/identidade.ts`, que assina o ID token: a plataforma confere a assinatura de verdade |
| Os avisos de um provedor por SCIM | A sincronização do provedor de login | o próprio cenário (`tests/plataforma/contas-pelo-provedor.spec.ts` e `grupos-por-scim.spec.ts`), que chama `/api/scim/v2` com o token criado na tela |
| `git.example.com/mcp/…` | Um [servidor MCP](../operations/servidores-mcp.md) com credencial | `e2e/platform/mcp.py`, dentro do mesmo servidor. O pedido sai de dentro da sandbox com a configuração que o agente recebeu |
| `git.example.com/mcp-login/…` e `/entrar/…` | Um servidor MCP que pede o login de cada pessoa, e o servidor de login dele | `e2e/platform/mcp_login.py`: cadastro automático, PKCE, renovação de uso único e revogação. A página em que a pessoa autoriza é o navegador do cenário que serve, por `support/mcp.ts` |
| `git.example.com/slack/…` e `/google-chat/…` | O Slack e o Google Chat | `e2e/platform/conversas.py` guarda o que a plataforma mandou. Quem escreve à plataforma é o cenário, por `support/conversa.ts`, que assina como cada serviço |
| `git.example.com/hooks/…` | O programa que recebe os [webhooks](webhooks.md) | o mesmo `scm.py`. A assinatura é conferida com o exemplo em Node, e a rede dos testes é liberada por `CP_WEBHOOK_ALLOWED_CIDRS`. Um segundo control plane, sem essa variável, recusa o mesmo destino |
| Base de falhas do Trivy | a que a plataforma baixa todo dia | `e2e/vulndb`: duas falhas inventadas, com a data do dia. O verificador é o de verdade |
| Login com senha | Keycloak | é o login da própria plataforma (`CP_AUTH_MODE=local`) |

O resto é o ambiente local (`deploy/compose/docker-compose.yml`) com os ajustes de `e2e/platform/compose.yml`. Os binários e a interface são compilados na sua máquina e montados em imagens prontas, então os Dockerfiles `go` e `web` **não** são exercitados aqui.

## Para escrever um cenário

Importe `test` de `support/test.ts`. Cada teste ganha uma pessoa só dele, então um não vê as sandboxes do outro e todos rodam em paralelo.

| Ajudante | O que faz |
|---|---|
| `person`, `newPerson("Bia", "admin")` | cria uma conta, com a API já logada em `person.api` |
| `app` | a página, com `person` já dentro da plataforma |
| `signIn(page, person)` | entra pela tela de login |
| `createSandbox(page, título)`, `person.createSandbox({ title })` | cria a sandbox e espera conectar, pela interface ou pela API |
| `openSession(page, sandbox, nome)` | abre a sessão e devolve o terminal: `type(linha)`, `expectText(texto)` |
| `sandboxAction(page, sandbox, ação)` | escolhe uma ação no menu da sandbox |
| `ageLogins(email, "started", minutos)` | envelhece os logins da pessoa, pelo começo (`started`) ou pelo último uso (`used`) |
| `ageOwner(email, minutos)` | faz parecer que a pessoa deu o controle, e usou a plataforma pela última vez, há mais tempo |

- Um cenário que muda ajustes da plataforma inteira (limites, agentes homologados) vai em `e2e/tests/plataforma`: esses rodam depois dos outros, um por vez, e cada um desfaz o que mudou.
- O acesso das sandboxes à plataforma vale 1 minuto (`CP_AGENT_TOKEN_TTL` em `e2e/platform/compose.yml`), o menor prazo aceito: todo cenário mais longo passa por renovações.
- O que reinicia os serviços da plataforma, como a troca da `AGENT_KEY`, vai em `e2e/tests/chave`, que roda sozinho, por último.
- Uma sandbox sem uso por 2 minutos é suspensa (`CP_IDLE_TIMEOUT` em `e2e/run.ts`). Um cenário comum tem 90 segundos e não chega lá.
- As rotinas da plataforma rodam em ritmo mais curto que o de fábrica, para ninguém esperar por elas: ociosas a cada 5 segundos (`CP_IDLE_CHECK_INTERVAL`, 1 minuto de fábrica) e sandboxes sem conexão conferidas depois de 10 (`CP_LOST_AFTER`, 2 minutos).
- Prepare pela API o que não é o assunto do teste, e faça pela interface o que é.
- Espere por um estado, nunca por um tempo: `expect` e `expect.poll` já tentam de novo.
- Procure pelo papel e pelo nome acessível (`getByRole`, `getByLabel`), como a pessoa.

## Backup

No CI, os cenários comuns, os que mudam ajustes da plataforma, o do editor no navegador (`@editor`) e o backup rodam em quatro máquinas, cada uma com a própria plataforma. Por isso um cenário não pode contar com o que outro grupo deixou. A máquina dos que mudam ajustes também roda `make browser-test`, que testa o `agentd` com o Chromium da imagem.

`make backup-check` usa a mesma plataforma descartável, com `e2e/backup` no lugar dos cenários: ele [restaura um backup](../operations/backup.md#como-é-testado) em outra, que o próprio teste sobe com o nome da execução mais `-b`. Fica à parte porque a cópia leva o banco inteiro, com as sandboxes dos outros testes.

## Isolamento

Outras plataformas podem usar o mesmo Docker: o seu `make up` e outros `make e2e`. Cada execução tem um nome próprio, `ra-e2e-<máquina>-<processo>-<aleatório>`, e a limpeza só procura por ele.

| Recurso | Como não se mistura |
|---|---|
| Serviços, volumes e redes | projeto do compose com o nome da execução |
| Porta | só a da interface, em `127.0.0.1`, escolhida livre |
| Sandboxes, volumes e imagens que o control plane cria | rótulo `remote-agents.instance` |
| Imagem da sandbox | tag com o nome da execução |
| Segredos | gerados em `e2e/.run`; o `.env` do ambiente local não é lido |

As únicas sobras são propositais: `remote-agents-e2e/sandbox-base`, a base da imagem da sandbox, `remote-agents-e2e/browser`, o navegador dela, e `remote-agents-e2e/web-editor-base`, o editor no navegador, que aceleram as próximas execuções. No construtor clássico do Docker (sem o buildx), a etapa `mise` dela também fica, como imagem sem nome. Quando o Dockerfile muda, nascem outras; apague as antigas com `docker rmi`. Se uma execução for morta à força (`kill -9`), a próxima na mesma máquina recolhe o que ela deixou.

### Vários control planes no mesmo Docker

O rótulo vem da variável `CP_INSTANCE_ID` do control plane (letras minúsculas, números e hífens). O control plane só mexe em containers, volumes e imagens que estão no banco dele, com duas exceções, que acham as imagens por rótulo: as etapas de construção que sobram ao instalar um agente e a [limpeza das imagens](../operations/limpeza-de-imagens.md), se alguém a ligar. Com `CP_INSTANCE_ID`, elas só alcançam as da própria instância. Sem a variável, nada muda nos recursos que já existem.
