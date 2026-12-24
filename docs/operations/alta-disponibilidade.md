# Alta disponibilidade

Com a reserva ligada, uma segunda réplica do control plane e uma do Relay esperam prontas e assumem quando a primeira cai, trava, perde a rede ou é atualizada. Só uma de cada trabalha por vez, e cada serviço troca sozinho: a queda de um não mexe no outro. Vem desligada, e só existe no Kubernetes: no Docker Compose continua uma réplica.

As sandboxes não dependem disto para continuar vivas: com ou sem reserva, os agentes seguem trabalhando enquanto os dois estão fora. O que a reserva encurta é o tempo sem interface, sem API, sem tarefas novas e sem terminal. Por que é assim: [ADR 0058](../adr/0058-reserva-do-control-plane.md) e, para o Relay, [ADR 0062](../adr/0062-reserva-do-relay.md).

## Ligar

Antes, confira:

- Kubernetes 1.30 ou mais novo (`kubectl version`), com dois nós que aceitem o control plane e o Relay.
- OpenBao, com o `openbaoURL` nos seus valores.
- `CP_DATABASE_URL`, no Secret `remote-agents`, apontando **direto para o Postgres**. Com um PgBouncer no meio, o control plane não sobe e diz por quê.
- No Postgres, até 10 conexões a mais que hoje.

```yaml
highAvailability:
  enabled: true
  leaseSeconds: 15     # de 10 a 120
  distinctNodes: true  # false aceita as duas réplicas no mesmo nó, que cai com elas
```

Numa instalação que já roda, **marque antes os pods que estão no ar**:

```sh
kubectl -n ra-control label pod -l 'app in (controlplane, relay)' remote-agents.active=true
```

Com a opção, o tráfego só vai ao pod com esse rótulo, e os antigos não o têm. Sem este passo, se a réplica nova não subir, a plataforma fica fora do ar, embora os pods antigos continuem de pé. Se um deles for trocado antes do próximo passo, repita o comando.

Quem já usava a reserva na 0.9.0, em que ela era só do control plane, marca apenas o Relay: `kubectl -n ra-control label pod -l app=relay remote-agents.active=true`.

Aplique com o `helm upgrade` de sempre e confira:

```sh
kubectl -n ra-control get pods -l 'app in (controlplane, relay)' -L remote-agents.active
```

As duas de cada ficam `Running` e prontas, e uma tem `true` na última coluna: é ela que atende. Só desta vez, a réplica nova espera a antiga terminar, porque a antiga ainda não sabe passar a vez. A do control plane espera mais um `leaseSeconds`.

Se as novas não ficarem prontas, a antiga continua atendendo. Veja o motivo com `kubectl -n ra-control logs -l 'app in (controlplane, relay)' --prefix --tail 20`: quase sempre é um PgBouncer no caminho, o OpenBao ou uma permissão do banco. Um pod em `Pending` é falta de um segundo nó. Para voltar, aplique com `highAvailability.enabled: false`.

### Escolher o prazo

`leaseSeconds` é quanto a reserva espera sem notícia da ativa antes de assumir. Menor assume antes. Maior tolera um banco lento: a ativa que não fala com o banco por dois terços do prazo para de trabalhar, mesmo que não haja outra. O prazo vale para os dois serviços, e o Relay também depende do banco, pelo control plane.

## O que cobre

Tempo sem interface medido por `make kube-standby-check`, em dois nós kind na mesma máquina, com o prazo de 15 segundos:

| O que acontece com o control plane | O que a reserva faz | Interface e API paradas |
|---|---|---|
| O processo ou o pod morre sem aviso | Assume quando o prazo vence | 16 s |
| O processo trava ou congela | Assume quando o prazo vence. Se ele voltar, não fala com mais ninguém e termina | 16 s |
| A réplica perde a rede | A isolada para sozinha em 10 s, e a outra assume aos 15 | 16 s |
| Atualização, `helm upgrade` | A antiga termina o que está no meio, entrega a vez e sai | 1 a 6 s, sem nada no meio |
| Pod apagado, nó esvaziado (`kubectl drain`) | O mesmo | 1 a 2 s, sem nada no meio |
| O Postgres para por mais de 10 s e volta | A ativa para. Quando ele volta, a reserva espera o prazo inteiro antes de assumir | 17 s depois da volta |

Quando é o Relay que cai, a interface e a API continuam, e o que para são os terminais, os previews e os pedidos dos agentes à plataforma:

| O que acontece com o Relay | Terminais parados |
|---|---|
| Morre, trava, congela ou perde a rede | 17 a 23 s |
| Atualização, pod apagado, nó esvaziado | 3 a 7 s |

São os 15 segundos do prazo mais o que as sandboxes levam para reconectar.

**Se cai o nó com os dois ativos**, as esperas correm juntas: 15 a 17 s sem interface e 18 a 20 s sem terminal. Na atualização da 0.9.0 para uma versão com a reserva do Relay, os terminais ficaram parados por 7 a 19 s.

As medidas são de um cluster de teste com dois nós numa máquina só, com uma sandbox. O nó perdido foi simulado: congelado e sem rede. A volta de muitas sandboxes juntas foi testada só no limite que o Relay impõe, e não com centenas de sandboxes de verdade.

Com trabalho no meio, a troca pedida espera até 15 segundos. Se for a renovação de um login por OAuth, espera por ela, o que pode passar de 1 minuto: cortá-la faria a pessoa conectar a conta de novo.

Num cluster de verdade, some o que o seu ingress leva para perceber a troca.

O trabalho nas sandboxes continua, e as telas reconectam sozinhas. Um terminal que estava aberto na réplica isolada do control plane fica mudo por cerca de 30 segundos até perceber, e na travada, por cerca de 45; recarregar a página resolve antes. Se quem caiu foi o Relay, a tela aberta percebe junto com a troca.

O que foi digitado no instante da queda pode não ter chegado. A tela avisa quando algo ficou sem resposta, e nada é enviado de novo sozinho.

Uma sandbox criada antes da reserva do Relay mantém o agente de conexão antigo, que só percebe um nó perdido em alguns minutos. Suspender e retomar não o troca; só uma sandbox nova traz o atual. Um convite encerrado durante a troca continua encerrado. A réplica que perdeu a vez fecha as conexões, termina e volta como reserva.

## O que não cobre

A reserva protege o control plane e o Relay, e não o resto. Estes são de quem instala:

| Queda | O que acontece | O que fazer |
|---|---|---|
| Postgres | Nada funciona sem ele. Fora por mais de 10 segundos, a ativa para; quando ele volta, uma das duas assume | Postgres com réplica e troca automática. Com réplica assíncrona, as últimas gravações podem se perder na troca |
| OpenBao | A interface abre; contas, variáveis e sandboxes novas falham | OpenBao com réplicas e abertura automática |
| Proxy de saída, que tem uma réplica | As sandboxes ficam sem internet até o Kubernetes o refazer. Se o **nó** dele cai, isso leva alguns minutos | Nada a fazer hoje |
| Rede só entre o Relay e as sandboxes | O Relay continua na vez, porque alcança o control plane, e as sandboxes aparecem sem conexão | Apague o pod do Relay com o rótulo: a outra réplica assume |
| Rede só entre o control plane ativo e o Relay ativo | Os dois continuam na vez, porque o Relay renova a dele pela outra réplica do control plane. Os terminais ficam fora, e nada troca sozinho | Apague um dos dois pods com o rótulo. O do Relay costuma custar menos: a interface continua |
| Registry das imagens | Sandboxes ligadas continuam; as novas não baixam a imagem | Um registry externo com réplicas |
| Nó de uma sandbox | A sessão cai, e o que estava na memória se perde. O workspace volta se o volume puder ser montado em outro nó | StorageClass com volumes de rede |
| API do Kubernetes | Quem atende continua atendendo. Se a ativa do control plane cair nessa hora, a outra assume e só recebe tráfego quando a API voltar. **Se for o Relay, ninguém assume enquanto a API estiver fora**: sem ela, não dá para saber se um Relay sem reserva ainda está no ar. Quando ela volta, a reserva assume em segundos | Plano de controle do cluster com três nós |

## O que estava no meio

Uma queda sem aviso interrompe o que a ativa fazia. Quem assume retoma pelo que está no banco, como num reinício:

| Trabalho | Depois da troca |
|---|---|
| Sandbox sendo criada, retomada ou suspensa | Confere o que ficou no cluster: segue ligada ou suspensa, ou aparece como falha com **Retomar** |
| Sandbox sendo apagada | Termina de apagar |
| Tarefa esperando vaga | Volta para a fila, no mesmo lugar |
| Tarefa cujo agente ainda não tinha começado | Aparece como falha e pede para acionar de novo |
| Tarefa com o agente trabalhando | Continua |
| Imagem de blueprint sendo construída | Aparece como falha; salve ou atualize de novo |
| Conta sendo ligada por OAuth | Clique em conectar outra vez |
| Webhook de saída | É reenviado. O destino pode receber o mesmo evento duas vezes, com o mesmo `id` |

Não há retomada para:

- **Um agendamento que venceu no instante da queda**, entre avançar a data e criar a tarefa: essa execução se perde, e a próxima vem na hora dela. Repeti-la arriscaria rodar em dobro.
- **Um evento do servidor de código que chega durante a parada.** O GitLab e o GitHub mostram a entrega que falhou e permitem reenviá-la. Os [quadros](trabalhar-pelo-quadro.md) são consultados de novo e não perdem o movimento.
- **Um pedido que já tinha saído** para um serviço externo ou para o cofre: ele vale, mesmo que a resposta não tenha voltado. Se era a renovação de um login por OAuth, pode ser preciso conectar a conta de novo.

## Acompanhar

- `GET /api/readyz` diz o papel de quem respondeu. Sem reserva pronta, a ativa responde `degraded`, com `"standby": "unavailable"`; se falta a do Relay, com `"relay_standby": "unavailable"`. Com `"relay_route": "unavailable"`, o Relay na vez não recebeu o rótulo, e as sandboxes não chegam a ele: o alerta `RemoteAgentsRelaySemRota` avisa em 1 minuto.
- As métricas `remote_agents_active`, `remote_agents_active_since_timestamp_seconds` e `remote_agents_standby_replicas`, e os alertas `RemoteAgentsSemReserva` e `RemoteAgentsNinguemNaVez`: [observabilidade](observabilidade.md).
- Se a réplica que assumiu não consegue encerrar as conexões da anterior com o banco, ela não começa, e os registros dizem quantas faltam. O alerta `RemoteAgentsNinguemNaVez` dispara nesse caso e também numa migração que passa de 2 minutos.
- As métricas e os alertas valem para cada serviço, pelo rótulo `component`: `controlplane` ou `relay`.
- Nos registros, `control plane na vez` e `Relay na vez` trazem o número da vez, e `perdeu a vez`, a réplica que saiu.

O alerta de falta de reserva é o que mais importa: sem ela, tudo funciona, e a próxima queda para a plataforma.

## O que muda no cluster

- Duas réplicas do control plane, duas do Relay e duas da interface, em nós diferentes, e um `PodDisruptionBudget` para cada, que deixa sair uma por vez.
- Um control plane ou um Relay travado reinicia em cerca de 40 segundos, e não em 2 minutos.
- O pod da interface usa três `sysctls` de rede (`net.ipv4.tcp_keepalive_*`), que o Kubernetes considera seguros. Se uma política do cluster os proíbe, libere-os.
- Os Services `controlplane` e `relay` só mandam tráfego ao pod com o rótulo `remote-agents.active`. O `controlplane-turn`, novo e sem IP próprio, dá ao Relay o endereço de todas as réplicas do control plane, por onde ele disputa a vez.
- O control plane passa a poder listar e alterar pods de `ra-control`. Uma `ValidatingAdmissionPolicy` reduz isso a esse rótulo, nas próprias réplicas e nas do Relay. O Relay continua sem conta no cluster e sem acesso ao banco.
- Nada muda nas políticas de rede.

## Desligar

Volte `highAvailability.enabled` para `false` e aplique. Fica uma réplica de cada, como antes, e dá para [voltar à versão anterior](versoes.md#voltar-atrás), que ignora as tabelas a mais no banco.
