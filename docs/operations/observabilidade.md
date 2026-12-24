# Observabilidade

Como saber se a plataforma está bem: prontidão, métricas do Prometheus, alertas e registros. Tudo o que está aqui vem desligado ou no modo mais discreto; ligue o que for usar.

## Vida e prontidão

| Endereço | Diz | Quando falha |
|---|---|---|
| `GET /api/healthz` (control plane) | O processo está vivo | Só se ele travar |
| `GET /api/readyz` (control plane) | Se ele pode atender, e o estado de cada dependência | 503 sem o banco |
| `GET /healthz` (Relay, 8080; proxy de saída, 3128) | O processo está vivo | Só se ele travar |

O `readyz` responde sem login, por isso traz só nomes e estados; o motivo de cada falha está nos registros:

```json
{"status": "degraded", "checks": {"database": "ok", "relay": "ok", "vault": "unavailable"}}
```

- `unavailable` (503): falta o banco, e nada funciona sem ele.
- `degraded` (200): o cofre ou o Relay está fora. O control plane continua no ar, porque a interface ainda serve para ver o que há e explicar o problema.

Com [reserva](alta-disponibilidade.md), a resposta traz também `role`: `active` na réplica que atende, `standby` na que pode assumir e `starting` na que acabou de assumir. A ativa sem ninguém para substituí-la responde `degraded`, com `"standby": "unavailable"`; sem reserva do Relay, com `"relay_standby": "unavailable"`; e, se o tráfego das sandboxes não vai para o Relay que está na vez, com `"relay_route": "unavailable"`. O Relay responde o papel dele em `GET /readyz`, só dentro do cluster. A reserva que não alcança o banco responde 503.

Cada dependência tem 2 segundos para responder, e o resultado vale por 5: consultar mais vezes não pesa sobre elas. No chart, a `livenessProbe` usa o `healthz` e só reinicia um processo travado por cerca de dois minutos. Reiniciar porque o banco caiu não o traria de volta e ainda interromperia as operações em andamento.

## Métricas

As sandboxes alcançam o Relay e o proxy de saída pela rede. Por isso as métricas ficam em **outra porta**, que não abre se você não pedir, e nunca na porta de um serviço.

| Variável | Serviço |
|---|---|
| `CP_METRICS_ADDR` | control plane |
| `RELAY_METRICS_ADDR` | Relay |
| `EGRESS_METRICS_ADDR` | proxy de saída |
| `METRICS_TOKEN` | os três: token de 16 caracteres ou mais, enviado como `Authorization: Bearer` |

O endereço é o da rede da plataforma, como `10.0.0.5:9464`. Em todas as interfaces (`:9464`), o serviço só sobe com `METRICS_TOKEN`, porque a porta apareceria também do lado das sandboxes.

### No Docker Compose

Em `deploy/compose/.env`:

```sh
METRICS_PORT=9464
METRICS_TOKEN=um-token-longo   # opcional
```

Depois do `make up`, ligue o seu Prometheus à rede `remote-agents-platform` e colete de `controlplane-metrics:9464`, `relay-metrics:9464` e `egress-metrics:9464`. Esses nomes só existem nessa rede, e nada é publicado na máquina.

### No Kubernetes

```yaml
metrics:
  enabled: true
  from: # quem coleta; sem isto, o chart não instala
    - namespaceSelector: { matchLabels: { kubernetes.io/metadata.name: monitoring } }
  tokenKey: METRICS_TOKEN # opcional: chave do existingSecret
  serviceMonitor: { enabled: true, labels: { release: prometheus } } # com o Prometheus Operator
```

O que separa as sandboxes das métricas é a NetworkPolicy, como no resto do chart. Se o seu cluster não a aplica em todos os nós, use também o `tokenKey`. Sem o Operator, colete dos Services `controlplane-metrics`, `relay-metrics` e `egress-metrics`.

### O que cada uma diz

Todas têm o rótulo `component`. Nenhuma leva e-mail, id, título, repositório, endereço ou domínio: cada rótulo aceita só uma lista de valores, e o que vier de fora vira `other`. O detalhe está nos registros.

| Métrica | O que diz |
|---|---|
| `remote_agents_build_info` | Versão em execução (`version`); sempre 1 |
| `remote_agents_http_requests_total` | Pedidos por `route` (o padrão, como `/api/v1/sandboxes/{id}`), `method` e `status` (`2xx`, `5xx`…) |
| `remote_agents_http_request_duration_seconds` | Duração por `route` e `method`; os WebSockets ficam de fora |
| `remote_agents_dependency_up` | 1 se o `database`, o `vault` ou o `relay` responde ao control plane. Com [reserva](alta-disponibilidade.md), também `relay_route`: 0 quando as sandboxes não têm caminho até o Relay que está na vez, e dispara `RemoteAgentsRelaySemRota` |
| `remote_agents_active` | Com [reserva](alta-disponibilidade.md): 1 na réplica que atende, 0 na que espera e na que assumiu e ainda se prepara |
| `remote_agents_active_since_timestamp_seconds` | Desde quando a réplica ativa está na vez, por `component`: `controlplane` ou `relay` |
| `remote_agents_standby_replicas` | Quantas reservas podem assumir agora; 0 dispara `RemoteAgentsSemReserva` |
| `remote_agents_sandboxes` | Sandboxes por `state` |
| `remote_agents_sandbox_operation_duration_seconds` | Quanto levou cada `operation` (`create`, `resume`, `suspend`, `delete`) que deu certo |
| `remote_agents_sandbox_operation_failures_total` | Operações que falharam, por `reason` (`timeout`, `vault`, `docker_unavailable`, `missing_resource`, `provider`, `other`) |
| `remote_agents_lifecycle_decisions_total` | O que a plataforma decidiu sozinha, por `decision`: suspender por falta de uso (`suspend_idle`) ou com a tarefa concluída (`suspend_done`), avisar que vai apagar (`delete_notice`), guardar por causa de trabalho não enviado (`delete_hold`), apagar uma esquecida (`delete_forgotten`) ou de tarefa concluída (`delete_done`), pôr uma tarefa à espera de vaga (`task_wait`) e perceber um container removido (`container_lost`) ou parado (`container_stopped`) por fora. `container_recovered` conta as recuperadas, `budget_notice`, os avisos de [orçamento](orcamento.md) de um time, e `budget_block`, o que a automação adiou ou pulou porque o time atingiu o dele |
| `remote_agents_tasks` | Tarefas autônomas por `state` e `source` (`gitlab`, `github`, `schedule`, `grafana`…) |
| `remote_agents_scheduler_lag_seconds` | Atraso da tarefa agendada que mais espera; até uns 20 segundos é normal |
| `remote_agents_webhook_queue_lag_seconds` | Atraso da entrega de webhook que mais espera, sem contar os destinos que estão falhando; poucos segundos é normal |
| `remote_agents_webhook_deliveries_total` | Tentativas de entrega dos webhooks, por `result`: `delivered`, `retry` (falhou e tenta de novo), `failed` (desistiu), `discarded` (quem criou perdeu o acesso, ou a organização desligou) |
| `remote_agents_webhook_delivery_duration_seconds` | Duração das tentativas de entrega |
| `remote_agents_routine_last_success_timestamp_seconds` | Última rodada boa de cada `routine` (ou a partida do processo) |
| `remote_agents_routine_failures_total` | Rodadas que falharam, por `routine` |
| `remote_agents_vault_requests_total` | Chamadas ao cofre, por `operation` e `result` |
| `remote_agents_vault_token_renewed` | 1 se a última renovação do token do cofre deu certo, 0 se falhou. A primeira é na partida; as outras, a cada 24 horas |
| `remote_agents_vault_token_ttl_seconds` | Tempo até o token do cofre vencer; ausente se ele não vence |
| `remote_agents_image_scans_total` | Verificações de imagem, por `result`: `scanned` ou `unverified` |
| `remote_agents_image_scan_duration_seconds` | Duração das verificações de imagem |
| `remote_agents_image_scan_db_timestamp_seconds` | De quando é a [base de falhas](seguranca-blueprints.md#a-base-de-falhas) em uso; ausente sem ela |
| `remote_agents_image_signature_refused_total` | Imagens recusadas porque a assinatura não confere. Qualquer valor acima de zero merece investigação |
| `remote_agents_image_leftovers` | [Imagens sem uso](limpeza-de-imagens.md) na última lista; 0 com a limpeza desligada |
| `remote_agents_image_leftover_bytes` | Quanto elas ocupam |
| `remote_agents_images_removed_total` | Imagens sem uso apagadas, pela rotina ou por alguém |
| `remote_agents_registry_stopped` | 1 enquanto o registry do cluster está parado para recuperar o disco |
| `remote_agents_blueprint_runs_total` | Rodadas da [manutenção dos blueprints](manutencao-dos-blueprints.md), por `kind` (`test`, `image`, `workspace`), `reason` (`edit`, `schedule`, `fix`, `manual`) e `result` (`done`, `failed`, `canceled`, `skipped`) |
| `remote_agents_blueprint_run_duration_seconds` | Duração das rodadas, por `kind`, com a espera por uma vaga |
| `remote_agents_blueprint_runs_waiting` | Rodadas que esperam uma vaga agora |
| `remote_agents_blueprint_upkeep_paused` | Blueprints cuja atualização automática parou e espera uma pessoa |
| `remote_agents_provider_requests_total` | Chamadas ao Docker ou ao Kubernetes, por `operation` e `result` |
| `remote_agents_scm_requests_total` | Chamadas à API do GitLab e do GitHub, por `provider` e `result` |
| `remote_agents_db_pool_connections` | Conexões com o banco, por `state` (`in_use`, `idle`) |
| `remote_agents_db_pool_max_connections` | Limite de conexões |
| `remote_agents_db_pool_waits_total` | Vezes em que alguém esperou por uma conexão |
| `remote_agents_relay_agents` | Sandboxes conectadas ao Relay |
| `remote_agents_relay_terminals` | Terminais abertos no navegador |
| `remote_agents_egress_connections_total` | Pedidos de saída por `decision`: `allowed`, `denied_host`, `denied_blueprint` (a organização libera, a sandbox é mais restrita), `denied_unknown_caller` (não se sabe de que sandbox é a conexão), `denied_ip_or_port`, `denied_internal_address` (o nome está liberado, mas [aponta para a rede interna](rede.md#destinos-na-rede-interna)), `denied_tls_name`, `upstream_error` |
| `remote_agents_egress_caller_lookups_total` | Perguntas do proxy sobre de quem é uma conexão, por `result`: `sandbox`, `build`, `unknown`, `ambiguous`, `stale` (sem resposta, valeu a última) e `error` (sem resposta, a conexão foi recusada). Sem listas por blueprint, ele só pergunta ao recusar |
| `remote_agents_egress_tunnels_closed_total` | Conexões abertas que o proxy cortou, por `reason`: `list` (o destino saiu da lista) e `caller` (o endereço mudou de dono) |
| `remote_agents_network_requests_pending` | [Pedidos de destinos](rede.md#pedir-um-destino) à espera de resposta |
| `remote_agents_network_lists_in_use` | 1 se os destinos de alguma sandbox dependem do blueprint dela |
| `remote_agents_network_identity_ok` | 1 se a plataforma reconhece de qual sandbox vem o tráfego, 0 se não; ausente enquanto não há tráfego para conferir |

Em `result`, `refused` é a recusa esperada (o token da pessoa não pode, a issue não existe) e `error` é a dependência falhando. As rotinas são:

| `routine` | O que faz |
|---|---|
| `idle_suspend`, `repo_bases`, `agent_images` | Suspende as ociosas e apaga bases de repositório e imagens que sobraram |
| `scim` | Avisa quem administra que o [SCIM](contas-pelo-provedor.md#trocar-o-token) de um provedor está sem token que valha, vai ficar ou parou, apaga os registros antigos e termina o que faltou mudar nos times pelos grupos. Falhando, os avisos atrasam, e quem saiu de um grupo pode continuar no time |
| `network` | Vence pedidos e liberações de rede e avisa as que estão para vencer |
| `images`, `image_scans` | Assina as imagens, encerra as exceções vencidas e decide as versões que esperam; baixa a base de falhas e verifica as imagens |
| `image_cleanup` | Religa o registry que ficou parado, lista as imagens sem uso uma vez por dia, apaga as que passaram do prazo e recupera o disco |
| `blueprint_upkeep` | Leva adiante as [rodadas da manutenção](manutencao-dos-blueprints.md), começa as atualizações na hora marcada e apaga as sandboxes de teste que terminaram. Falhando, as versões novas que precisam de teste ficam à espera, e as atuais continuam valendo |
| `lost_containers` | Confere se o container das sandboxes sem conexão ainda existe. Falha sem marcar nenhuma se todas sumiram com os volumes: [confira a qual Docker ou cluster a plataforma está ligada](backup.md#recuperar-uma-sandbox-removida-por-fora) |
| `usage` | Registra, a cada minuto, que a plataforma está no ar. Falhando, [o painel de uso](uso.md) pode perder o fim de quem cair junto com a plataforma |
| `retention` | Apaga, em lotes, os registros que passaram do [prazo](auditoria.md#por-quanto-tempo-guardar). Falhando, eles ficam guardados por mais tempo |
| `budgets` | Confere, a cada 5 minutos, o gasto dos times que têm [orçamento](orcamento.md) e avisa em 80% e 100%. Falhando, os avisos atrasam; a tela continua certa |
| `prints` | Apaga os [prints do navegador](navegador.md) que passaram do prazo |
| `alerts` | Avisa a pessoa, e os webhooks, de que uma sessão precisa dela |
| `webhooks` | Tira da fila as entregas dos webhooks e apaga o histórico velho |
| `splits` | Leva adiante as [tarefas divididas](tarefas-divididas.md): cria a sandbox de cada parte, abre o agente e desliga a de quem terminou. Falhando, elas ficam onde estão e seguem na rodada seguinte |
| `schedules`, `done_tasks` | Começa as tarefas agendadas e encerra as concluídas; medem a leitura do banco que abre cada rodada |
| `network_policy` | O proxy de saída busca a lista de rede no control plane |

O git das sandboxes também passa pela plataforma: um clone que falha aparece em `remote_agents_http_requests_total`, na rota `/internal/git/` do control plane.

As contagens do banco são lidas no máximo a cada 15 segundos. Se a leitura falha, a série some em vez de repetir um valor velho. Há ainda as métricas padrão do Go e do processo (`go_*`, `process_*`).

## Alertas e painel

Em [`deploy/observability`](../../deploy/observability):

- **`alertas.yml`**: regras do Prometheus. Cada uma traz na descrição o que olhar primeiro. Os limites são um ponto de partida: ajuste ao tamanho da sua instalação.
- **`grafana.json`**: painel para importar no Grafana (Dashboards > Import), com a fonte de dados à escolha.

**Token do cofre:** crie-o com período de **72 horas ou mais**. O control plane o renova a cada 24 horas, e `RemoteAgentsTokenDoCofreVencendo` dispara quando faltam menos de 24. Com período de até 48 horas, o alerta dispararia mesmo com tudo certo; com até 24, o token pode vencer entre duas renovações, e os segredos ficam inacessíveis.

`make observability-check` confere e testa as regras com o `promtool`; rode-o depois de mudar uma.

## Registros

| Variável | Valores | Padrão |
|---|---|---|
| `LOG_FORMAT` | `text`, `json` | `text` |
| `LOG_LEVEL` | `debug`, `info`, `warn`, `error` | `info` |

Valem nos quatro programas. No Compose, ponha-as em `deploy/compose/.env`; no chart, em `logs.format` e `logs.level`. Com um valor que não existe, o serviço não sobe e diz qual é. O `agentd`, dentro da sandbox, só avisa e segue no padrão: a plataforma não envia estas variáveis às sandboxes, porque os programas da pessoa também as leriam; para mudá-las, use a imagem do blueprint.

### Seguir um pedido

Toda resposta da API traz `X-Request-Id`, e a interface mostra o número nos erros inesperados. Ele aparece no campo `pedido` de cada linha que o pedido causou no control plane, no Relay e no que continuou em segundo plano, como criar a sandbox:

```sh
docker compose -f deploy/compose/docker-compose.yml logs | grep 0b9f1b1e-6f0a-4f5e-9c3b-2f8f0f1f2a3b
```

Quem chama pode enviar o próprio número, em formato UUID; qualquer outro formato é trocado por um novo. As falhas do servidor (5xx) ganham uma linha no nível `warn`, e no `debug`, todos os pedidos ganham. Com `LOG_LEVEL=error`, essa linha some e ficam só os erros internos e os pânicos: prefira `warn` para ter menos registros sem perder as falhas. Um pedido que alguém abandonou conta como `4xx`, e uma resposta cortada no meio, como `5xx`, mesmo que o status enviado tenha sido 200.

As linhas das tarefas autônomas não levam o número, porque elas não nascem de um pedido só: procure pelo id da tarefa ou da sandbox.

### O que não vai para os registros

Nem texto de sessão, nem o que se digita no terminal, nem segredo. Como última barreira, o que parecer credencial num erro (senha em URL, `Bearer`, `token=`, os prefixos de token do GitLab e do GitHub) sai como `***`.

Eles dizem, sim, ids de sandbox e de usuário, domínios acessados pelas sandboxes e endereços de rede. Guarde-os como dado interno.
