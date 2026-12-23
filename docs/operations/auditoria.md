# Auditoria e retenção

A auditoria registra o que cada pessoa, cada agente e a própria plataforma fizeram. Aqui está como levá-la para fora, por arquivo ou de forma contínua, e por quanto tempo cada registro fica guardado.

| O que | Quem | Onde |
|---|---|---|
| Ler | Administrador e auditor | **Configurações → Auditoria** |
| Exportar um arquivo | Administrador e auditor, também com um [token](../development/api-tokens.md) de escopo `audit:export` | O botão **Exportar**, ou `GET /audit/export` |
| Entregar a um sistema | Administrador | **Configurações → Webhooks** |
| Mudar os prazos | Administrador, só pelo navegador | **Configurações → Retenção de dados** |

## Exportar um arquivo

Escolha o período e o formato. O arquivo traz **todas** as ações do período, da mais antiga para a mais nova, e não só as que o filtro da tela mostra.

- **CSV**, para planilhas. Um texto que a planilha tomaria por fórmula sai com um apóstrofo na frente.
- **JSON Lines**, para sistemas: um registro por linha, no mesmo formato da entrega contínua.

Cada exportação entra na própria auditoria (`audit.export`), com quem a fez e os filtros. Se ela não puder ser registrada, nada é baixado. Se algo falhar no meio, o download falha: um arquivo que terminou está completo.

Pela API, com os [filtros da lista](../development/api-rest.md#listas):

```sh
curl --fail --header "Authorization: Bearer $RA_TOKEN" --output auditoria.jsonl \
  "$RA_URL/api/v1/audit/export?format=jsonl&at__gte=2026-01-01T00:00:00Z&at__lt=2026-02-01T00:00:00Z"
```

> **Numa carga periódica, termine o período um minuto atrás.** Uma ação que ainda estava sendo gravada no último instante ficaria fora deste arquivo e do próximo.

## Entregar a um sistema

Para um SIEM receber cada ação logo que ela acontece, crie um [webhook](../development/webhooks.md) **de toda a organização** e marque **Uma ação entrou na auditoria** (`audit.recorded`). Só esse alcance a recebe. Vale tudo o que vale para os outros webhooks: a assinatura, a lista de destinos, a recusa da rede interna e o histórico.

A auditoria tem regras mais longas, porque um buraco nela importa mais:

- **O destino pode ficar 72 horas fora do ar** sem perder nada. A plataforma tenta de novo nesse prazo, sempre com o mesmo `id`: trate cada um uma vez.
- **Se registros se perdem, o webhook mostra o período que falta**, em **Configurações → Webhooks**, e a auditoria guarda o motivo (`webhook.lost`), no máximo uma vez por dia por webhook. Quem administra também é avisado no chat, se ligou os avisos pessoais: a tela não depende disso.
- **Se o destino não aceita nada por dois dias e uma entrega vence**, o webhook é desligado, com o mesmo aviso. O que já estava na fila espera, até completar 72 horas: religue a tempo, e ele sai.

Para preencher o buraco, exporte o período em JSON Lines: os `id` são os mesmos da entrega, e o que já chegou se reconhece.

### Quando alguém para a cópia

Pausar ou apagar o webhook, tirar dele a auditoria, trocar o endereço, desligar os webhooks da organização ou tirar o destino da lista **não passa calado**:

- O registro da mudança, com quem a fez, ainda vai ao destino, junto do que já estava na fila. Numa troca de endereço, o antigo recebe uma cópia da fila, e o novo segue sem buraco.
- Quem administra é avisado, e o webhook mostra desde quando o destino está sem a auditoria.
- Quando a cópia volta, o destino recebe um registro `webhook.resume` com o período que faltou.

As ações de enquanto ela está parada não ficam na fila: complete com o arquivo. Um webhook apagado e criado de novo não sabe do buraco do anterior.

> **Alerte por silêncio no seu sistema.** Quem controla a plataforma ou a rede pode impedir até o último registro de sair. Uma instalação em uso registra ações todo dia: ficar sem nenhuma por mais tempo que o normal é o sinal que ninguém daqui consegue apagar.

**Quem criou o webhook precisa continuar na administração.** Antes de tirar essa pessoa, crie outro: sem ela, nada sai, nem o que já esperava, e a perda é contada como acima.

**Quanto cabe:** cada destino recebe umas 2 entregas por segundo, somados os webhooks que apontam para ele, ou cerca de 170 mil por dia. Um pico maior espera na fila. Se o volume passa disso todo dia, os registros vencem em 72 horas: use a exportação periódica.

Se o seu sistema não recebe um `POST` assinado, ponha no meio um dos [programas de exemplo](../../examples/webhooks), que conferem a assinatura.

## O formato

```json
{
  "id": "evt-5d3c0b6e9a1f4c7d8e2b3a4c5d",
  "type": "audit.recorded",
  "version": 1,
  "timestamp": "2026-01-15T14:03:22.104512Z",
  "data": {
    "entry": {
      "id": "aud-8c1f0a7d",
      "action": "sandbox.create",
      "actor": { "id": "7b1f…", "name": "Ana" },
      "token": { "id": "tok-1", "name": "CI" },
      "target": "sbx-1",
      "detail": "linux-claude"
    }
  }
}
```

| Campo | O que é |
|---|---|
| `id` | O id do evento, o mesmo no arquivo e em toda tentativa de entrega |
| `timestamp` | Quando a ação aconteceu |
| `action` | O código da ação. Uma nova pode aparecer a qualquer momento |
| `actor` | Quem fez. Sem `id`, foi a própria plataforma |
| `token` | O token de API usado. Ausente, foi pelo navegador ou por um agente |
| `target` | No que se mexeu: uma sandbox, um time, uma pessoa |
| `detail` | O que mudou, num texto curto para gente. Não dependa do formato dele |
| `detailHidden` | Há um detalhe, e ele não sai da plataforma |

O CSV tem os mesmos dados, nas colunas `version`, `id`, `timestamp`, `entry_id`, `action`, `actor_id`, `actor_name`, `token_id`, `token_name`, `target`, `detail` e `detail_hidden`.

`version` muda se um campo sair ou mudar de sentido. Um campo novo, ou uma coluna nova no fim, não muda a versão: ignore o que não conhece.

**Nunca saem** segredos, a saída do terminal, as instruções, o que alguém escreveu a um agente nem o nome das sessões. O detalhe de uma ação que ninguém classificou também não sai, só `detailHidden`. **Saem** nomes de pessoas, times, repositórios e endereços: trate o arquivo e o destino como dado pessoal.

## Por quanto tempo guardar

Em **Configurações → Retenção de dados**. Enquanto ninguém mexe, vale o padrão.

| Registro | Padrão | Mínimo | O que é |
|---|---|---|---|
| Auditoria | Para sempre | 180 dias | O que cada pessoa e cada agente fez, e os pedidos de [rede](rede.md) já respondidos |
| Tarefas e revisões encerradas | Para sempre | 7 dias | As tarefas e as [revisões de código](revisor-de-codigo.md), a contar do último movimento. O que está em andamento, ainda tem sandbox ou tem o [CI acompanhado](correcao-do-ci.md) fica. O histórico das tentativas de correção sai com a tarefa. Um push num MR cuja revisão já saiu recebe um resumo novo, em vez de atualizar o anterior |
| Registros de execução | 400 dias | 93 dias | Quando cada sandbox ficou ligada, e as sessões e tarefas que abriram. O [painel de uso](uso.md) e o [custo](orcamento.md) saem daqui |

**Conversas, anexos, [prints](navegador.md) e quem [conduziu uma sessão](compartilhar-sessao.md#dar-o-controle) não estão aqui**: somem com a sandbox, no prazo de **Configurações → Tempos e limites**, onde os prints têm também o deles. O registro de quem conduziu e quando fica na auditoria.

Diminuir um prazo **apaga registros sem volta**. A tela mostra antes quantos sairiam e pede confirmação. Se outra pessoa mudou os prazos nesse meio-tempo, nada é salvo, e a tela mostra os de agora.

- **Uma tarefa apagada não é mais reconhecida.** Se o MR dela ainda estiver aberto, um comentário nele não chega ao agente, e o merge não a conclui. Acionar a issue de novo abre uma tarefa nova, que continua do branch que já existe. Num gatilho com quadro, a plataforma sabe que o MR está aberto e guarda a tarefa até ele fechar; nos outros, escolha um prazo maior que a vida dos seus MRs.
- **Um pedido de rede respondido** sai da tela em 30 dias e fica guardado pelo prazo da auditoria.
- **O mínimo da auditoria não se muda pela tela**, porque quem quisesse apagar o próprio rastro também poderia administrar. Quem opera a instalação o define em `CP_AUDIT_MIN_DAYS` (no chart, `audit.minDays`). Se ele sobe, os prazos menores já salvos sobem junto.
- **A limpeza** começa em até 10 minutos e segue em lotes pequenos, sem parar a plataforma. Um acúmulo de milhões de registros leva horas.
- **Cada lote fica na auditoria** (`retention.purge`), com o tipo, quantos saíram e de antes de quando, sem o conteúdo. Se esse registro não puder ser gravado, o lote não é apagado.
- **Os dias viram à meia-noite UTC.**
- **Os backups têm o prazo deles.** O que saiu daqui continua nas cópias até elas vencerem: [retenção do backup](backup.md#retenção-envio-e-teste-mensal).

## Até onde confiar

A auditoria é uma tabela do banco. A plataforma não oferece um jeito de mudar ou apagar um registro antes do prazo, mas **quem administra o banco consegue**. Para uma cópia fora do alcance dessa pessoa, entregue a auditoria a um sistema que outra equipe opere. O porquê de não haver uma corrente de hashes está no [ADR 0038](../adr/0038-auditoria-para-fora.md).
