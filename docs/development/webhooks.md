# Webhooks

Um webhook avisa um programa seu quando algo acontece na plataforma: uma tarefa terminou, um agente espera alguém, um merge request foi aberto. A plataforma faz um `POST` no endereço que você escolheu, com o evento em JSON, assinado.

> São os webhooks de **saída**. Para um evento de fora acionar um agente, use um [gatilho](ambiente-local.md#gitlab-e-automação).

## Criar um

1. Eles nascem **desligados**. Um administrador os liga em **Configurações → Webhooks** e, se quiser, limita os destinos a uma lista.
2. Na mesma tela, crie um com nome, endereço, de quem são os eventos e quais interessam.
3. Copie o segredo, que começa com `whsec_`. Ele aparece **uma vez**; guarde-o onde o seu programa guarda segredos.
4. Use **Enviar teste** e veja o resultado no histórico.

| Alcance | Quem cria | O que recebe |
|---|---|---|
| Meus recursos | Qualquer pessoa que usa a plataforma | O que é seu |
| De um time | Um maintainer do time | O que está no time |
| Da organização | Um administrador | Tudo |

Os de um time e os da organização contam que uma tarefa existe, o estado, o projeto e a issue dela, **também de tarefas que a tela não lista** para quem criou o webhook. Leve isso em conta ao escolher o destino.

O alcance é conferido de novo **em cada entrega**. Quem sai do time, é bloqueado ou vira auditor para de receber, inclusive o que já esperava para sair, e não lê mais os corpos no histórico. O que sai do time também deixa de ir para o webhook dele.

Um administrador também pode fechar um time, em **Configurações → Times**. O que é dele deixa de sair pelos webhooks do time e pelos pessoais; os da organização continuam.

O destino precisa ser `https`, com um certificado válido, e estar na internet. Para um endereço da rede interna, veja [Destinos internos](#destinos-internos).

## Receber

Cada pedido traz o evento no corpo e três cabeçalhos, no formato [Standard Webhooks](https://www.standardwebhooks.com):

| Cabeçalho | O que é |
|---|---|
| `webhook-id` | O id do evento, o mesmo a cada tentativa |
| `webhook-timestamp` | O horário da tentativa, em segundos |
| `webhook-signature` | `v1,` e o HMAC-SHA256, em base64, de `id.horário.corpo` |

**O seu programa precisa:**

1. **Conferir a assinatura** com os bytes exatos do corpo, antes de ler o JSON. A chave do HMAC é o que vem depois de `whsec_`, decodificado de base64. Compare em tempo constante.
2. **Recusar horários fora de 5 minutos.** Sem isso, quem capturar um pedido pode repeti-lo quando quiser. O relógio da máquina precisa estar certo.
3. **Tratar cada id uma vez.** A mesma entrega pode chegar duas vezes.
4. **Responder em até 10 segundos** com um 2xx. Se o trabalho demora, guarde o evento e responda.

Há programas prontos em Go, Node, Python e shell em [`examples/webhooks`](../../examples/webhooks), sem dependências. Os dois completos avisam num chat e disparam uma pipeline. Com uma biblioteca do Standard Webhooks, basta passar o segredo e os três cabeçalhos.

## Eventos

| Evento | Quando |
|---|---|
| `task.started` | Uma tarefa autônoma começou, ou voltou a trabalhar |
| `task.waiting` | Uma tarefa espera a pessoa, com o mesmo `reason` de `session.waiting`, ou um lugar na fila: `limit`, uma vaga entre as sandboxes dela; `team_limit`, uma entre as ligadas do time; ou `team_budget`, o orçamento do time. Sai um evento por espera, com o motivo do começo dela, mesmo que ele mude depois |
| `task.completed` | Uma tarefa terminou |
| `task.failed` | Uma tarefa falhou |
| `task.canceled` | Uma tarefa [saiu da fila](../operations/tarefas-em-espera.md) sem começar: alguém a tirou, o prazo venceu ou a issue não pede mais o trabalho |
| `sandbox.created` | Uma sandbox foi criada |
| `sandbox.ready` | Uma sandbox ficou pronta, nova ou retomada |
| `sandbox.suspended` | Uma sandbox foi suspensa |
| `sandbox.expiring` | Uma sandbox suspensa ganhou uma data para ser apagada, em `deleteAt`, ou a data mudou. Retomá-la ou fixá-la desfaz a data, sem outro evento. A de uma tarefa concluída com tudo enviado sai sem este evento |
| `sandbox.deleted` | Uma sandbox foi apagada |
| `sandbox.failed` | Uma sandbox falhou |
| `session.waiting` | Uma sessão espera a pessoa: `reason` é `approval`, `question`, `plan` ou `error` |
| `change.opened` | A plataforma abriu um merge request ou pull request |
| `blueprint.updated` | Uma versão de um blueprint passou no [teste](../operations/manutencao-dos-blueprints.md) e vale. `reason` é `edit`, `schedule`, `fix` ou `manual` |
| `blueprint.update_failed` | Uma versão não passou, e a anterior continua valendo. `blueprint.step` diz onde parou: `build`, `scan`, `test` ou, ao salvar o workspace, `save` |
| `audit.recorded` | Uma ação entrou na [auditoria](../operations/auditoria.md#entregar-a-um-sistema). Só no webhook **Da organização** |
| `ping` | O teste pedido na tela |

```json
{
  "id": "evt-5d3c0b6e9a1f4c7d8e2b3a4c5d",
  "type": "change.opened",
  "version": 1,
  "timestamp": "2026-01-15T14:03:22Z",
  "data": {
    "change": { "source": "gitlab", "ref": "!3", "titleHidden": true, "url": "https://git.example.com/acme/api/-/merge_requests/3" },
    "sandbox": {
      "id": "sbx-1", "state": "running", "titleHidden": true, "blueprint": "linux-claude",
      "repository": "https://git.example.com/acme/api", "url": "https://agentes.example.com/#/sandbox/sbx-1"
    },
    "owner": { "id": "7b1f…", "name": "Ana" },
    "team": { "id": "team-1", "name": "Pagamentos" }
  }
}
```

O formato de cada um está na seção `webhooks` de [`docs/api/openapi.json`](../api/openapi.json). Um campo novo pode aparecer a qualquer momento: ignore o que não conhece. Se um campo sair ou mudar de sentido, `version` muda.

- **Nunca vão no corpo** a saída do terminal, as instruções, o texto do agente, segredos e mensagens de erro. O evento diz que algo aconteceu; o detalhe se vê na plataforma, com login.
- **O título** da sandbox, da sessão, da tarefa e do merge request só vai no webhook de **Meus recursos**. Nos outros vem `titleHidden`, e o nome da sessão (`name`, `session`) não vem.
- **A ordem não é garantida.** `sandbox.ready` pode chegar antes de `sandbox.created`: use o `timestamp`.

## Quando o destino falha

- Qualquer resposta fora de 2xx, também um redirecionamento, é uma falha. A plataforma tenta de novo com intervalos crescentes, de segundos a horas, **por até 24 horas**; as de `audit.recorded`, por até 72.
- **410** desliga o webhook na hora: é o jeito de o destino dizer que não quer mais eventos.
- Um destino que só falha, há três dias ou mais, é desligado, e quem o criou recebe um aviso. Se ele leva a auditoria, são dois dias, e toda a administração é avisada. Depois de corrigi-lo, ligue de novo na mesma tela; os eventos desse intervalo não são reenviados, menos os da auditoria que ainda estão no prazo.
- O histórico guarda 7 dias, com horário, status, o corpo enviado e, se o destino respondeu, a duração. **Reenviar** repete o evento com o mesmo `id`. A resposta do destino não é guardada.
- O que passa 24 horas (72, na auditoria) sem nenhuma tentativa, como um evento que coincidiu com a pausa do webhook, é descartado.
- Pausar, apagar ou desligar descarta a fila, menos a da auditoria: [o que acontece com ela](../operations/auditoria.md#quando-alguém-para-a-cópia).
- Cada destino recebe no máximo 4 entregas ao mesmo tempo, e as de uma pessoa, 8. Com a fila lida a cada 2 segundos, são umas 2 por segundo por destino. A fila se reveza entre as pessoas.

O motivo da falha é sempre um destes:

| Na tela | O que houve |
|---|---|
| Endereço não permitido | O nome não existe, ou leva a um endereço de rede proibido. É a mesma mensagem nos dois casos, de propósito |
| Não respondeu | A conexão falhou ou passou de 10 segundos |
| Falha de TLS | O certificado não é válido para o nome, ou o destino não fala TLS |
| Recusou | Uma resposta fora de 2xx |
| Falha da plataforma | O cofre ou o banco não respondeu; tenta de novo e não conta contra o destino |

## Trocar o segredo

**Trocar segredo** mostra um valor novo. Por 24 horas cada entrega leva **duas** assinaturas, a do novo e a do antigo, separadas por espaço: troque o valor no seu programa nesse intervalo, sem perder nada. Se o segredo vazou, crie outro webhook e apague este, para o antigo parar na hora.

## Destinos internos

A plataforma recusa endereços da rede interna, o que impede alguém de usar um webhook para alcançar serviços de dentro. Quem opera a instalação abre exceções na configuração do control plane:

| Variável | Chart | O que faz |
|---|---|---|
| `CP_WEBHOOK_ALLOWED_CIDRS` | `webhooks.allowedCIDRs` | Faixas liberadas, separadas por vírgula (ex.: `10.20.30.0/24`). Libere só a rede dos destinos: todo webhook passa a alcançá-la. A maior faixa aceita é `/8` em IPv4 e `/48` em IPv6. Os endereços de metadados das nuvens não abrem nem assim |
| `CP_WEBHOOK_PROXY` | `webhooks.proxy` | Proxy HTTP por onde as entregas saem. As variáveis `HTTP_PROXY` não valem aqui |

> **Com um proxy, é ele quem barra a rede interna.** A plataforma recusa um IP proibido escrito no endereço, mas quem resolve os nomes é o proxy. Configure nele a recusa das faixas internas. Sem isso, o motivo da falha ainda diz, a quem cria um webhook, se algo atende num nome interno: "falha de TLS" quando atende, "não respondeu" quando não.

Para um destino que se alcança por NAT64, libere a faixa IPv4 dele: as faixas IPv6 que embutem um IPv4 (`64:ff9b::/96`, `64:ff9b:1::/48`, `2002::/16`, `2001::/32`, `::/96`) são recusadas. Se a sua rede usa um **prefixo de NAT64 próprio**, a plataforma não tem como reconhecê-lo: não o libere, e barre nele os endereços de metadados.

Um destino com certificado de uma autoridade interna precisa dela na imagem ou em `SSL_CERT_FILE`.
