# 0015 — Webhooks de saída: fila no banco, padrão aberto de assinatura e destino conferido na conexão

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

Só o Google Chat recebia avisos. Ligar outra ferramenta à plataforma exigia consultar a API sem parar. Enviar eventos resolve, mas faz o control plane, que está na rede interna, chamar endereços escolhidos por quem o usa, e leva dados para fora dela.

## Decisão

- **O evento é gravado na transação da mudança que o causou** (`webhook_deliveries`), pelo store. Ou os dois valem, ou nenhum: a queda do processo entre um e outro não perde nem inventa um evento. O alerta de uma sessão não está no banco; ele ganha um id calculado do próprio alerta, e vê-lo de novo não o repete.
- **Entrega ao menos uma vez, sem ordem garantida.** O `id` é o mesmo em toda tentativa, e quem recebe descarta a repetida. Cada entrega é pega com prazo (`FOR UPDATE SKIP LOCKED`): se o processo morre, ela volta à fila.
- **O alcance é conferido de novo na entrega.** Entre o evento e o envio a pessoa pode ter sido bloqueada ou saído do time. O que não passa é descartado, sem guardar o corpo. O recurso também pode ter mudado de time: vale o time de agora da sandbox e do gatilho. O último time do que foi apagado fica guardado por 7 dias (`webhook_last_teams`), e sem ele o evento não sai.
- **Corpos por tipo, com o mínimo.** Vão ids, estado, repositório, endereços e dono. Não vão a saída do terminal, as instruções, o texto do agente nem a mensagem de erro. O título e o nome da sessão só vão no webhook pessoal: os de time e da organização acabam em lugares que outras pessoas leem.
- **Os webhooks de time e da organização levam `task.*` e `change.opened`**, que são o uso principal deles. Com isso, mostram a existência, o estado, o projeto e a issue de tarefas que a tela não lista para o maintainer ou o administrador. A tela diz isso ao escolher o alcance, e um time pode fechar os dele.
- **Assinatura no formato [Standard Webhooks](https://www.standardwebhooks.com).** Já existe biblioteca para várias linguagens, e a conta cabe em poucas linhas sem ela.
- **O destino é conferido no momento da conexão**, com o IP já resolvido. Só passam endereços da internet. Um nome que muda de IP entre a conferência e a conexão não adianta, e redirecionamentos não são seguidos. A lista de faixas internas liberadas é da instalação (`CP_WEBHOOK_ALLOWED_CIDRS`), e não da interface: quem administra a plataforma não é, necessariamente, quem responde pela rede.
- **O motivo de uma falha vem de uma lista fixa**, e a resposta do destino não é guardada nem mostrada. Sem resposta HTTP, a duração também não aparece. Com qualquer deles, um webhook serviria para mapear e ler a rede interna.
- **Desligados até o administrador ligar.** Ele também pode limitar os destinos a uma lista e fechar um time (`noWebhooks`): o que é dele não sai pelos webhooks do time nem pelos pessoais.
- **A fila se reveza entre as pessoas.** A vez é de quem tem menos entregas no ar; os destinos lentos de umas não seguram as das outras.
- **Nenhum token de API os alcança.** Um webhook é um canal que continua aberto depois de o token ser revogado.

## Alternativas consideradas

- **Enviar logo depois da mudança, sem fila:** perde o evento quando o destino ou o control plane cai.
- **Uma fila externa (NATS, Redis):** mais uma peça para operar, e a gravação deixaria de ser atômica com a mudança.
- **Conferir o endereço só ao criar o webhook:** o DNS muda depois.
- **Mandar tudo pelo proxy de saída das sandboxes:** ele tem outra lista de destinos e outra finalidade; misturar as duas abriria às sandboxes os destinos dos webhooks.
- **Assinatura própria (`X-Signature`):** cada pessoa escreveria a conferência do zero, em geral sem o horário.

## Consequências

- Toda mudança de sandbox ou tarefa consulta a tabela de webhooks. Com eles desligados, é uma leitura a mais.
- Um evento novo entra em `events.go`, com o tipo do corpo; a especificação OpenAPI o publica na seção `webhooks`. Os nomes e campos publicados não mudam: um campo novo é livre, tirar um exige outra `version`.
- Quem recebe precisa tratar a repetida. Os exemplos em `examples/webhooks` fazem isso, e os testes os executam.
- Com `CP_WEBHOOK_PROXY`, quem confere o IP do destino é o proxy.
- Restaurar um backup descarta a fila: o que esperava já saiu, ou não vale mais.
- **Quem recebe um evento fica com ele.** Tirar a pessoa do time corta os próximos, não os que já foram.
