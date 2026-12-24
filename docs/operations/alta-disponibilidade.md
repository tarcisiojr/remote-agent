# Alta disponibilidade

Com a reserva ligada, uma segunda réplica do control plane espera pronta e assume quando a primeira cai, trava, perde a rede ou é atualizada. Só uma trabalha por vez. Vem desligada, e só existe no Kubernetes: no Docker Compose continua uma réplica.

As sandboxes não dependem disto para continuar vivas: com ou sem reserva, os agentes seguem trabalhando enquanto o control plane está fora. O que a reserva encurta é o tempo sem interface, sem API e sem tarefas novas. Por que é assim: [ADR 0058](../adr/0058-reserva-do-control-plane.md).

## Ligar

Antes, confira:

- Kubernetes 1.30 ou mais novo (`kubectl version`), com dois nós que aceitem o control plane.
- OpenBao, com o `openbaoURL` nos seus valores.
- `CP_DATABASE_URL`, no Secret `remote-agents`, apontando **direto para o Postgres**. Com um PgBouncer no meio, o control plane não sobe e diz por quê.
- No Postgres, até 6 conexões a mais que hoje.

```yaml
highAvailability:
  enabled: true
  leaseSeconds: 15     # de 10 a 120
  distinctNodes: true  # false aceita as duas réplicas no mesmo nó, que cai com elas
```

Numa instalação que já roda, **marque antes o pod que está no ar**:

```sh
kubectl -n ra-control label pod -l app=controlplane remote-agents.active=true
```

Com a opção, o tráfego só vai ao pod com esse rótulo, e o antigo não o tem. Sem este passo, se a réplica nova não subir, a plataforma fica fora do ar, embora o pod antigo continue de pé. Se o pod antigo for trocado antes do próximo passo, repita o comando.

Aplique com o `helm upgrade` de sempre e confira:

```sh
kubectl -n ra-control get pods -l app=controlplane -L remote-agents.active
```

As duas ficam `Running` e prontas, e uma tem `true` na última coluna: é ela que atende. Só desta vez, a réplica nova espera a antiga terminar e mais um `leaseSeconds`, porque a antiga ainda não sabe passar a vez.

Se as novas não ficarem prontas, a antiga continua atendendo. Veja o motivo com `kubectl -n ra-control logs -l app=controlplane --prefix --tail 20`: quase sempre é um PgBouncer no caminho, o OpenBao ou uma permissão do banco. Um pod em `Pending` é falta de um segundo nó. Para voltar, aplique com `highAvailability.enabled: false`.

### Escolher o prazo

`leaseSeconds` é quanto a reserva espera sem notícia da ativa antes de assumir. Menor assume antes. Maior tolera um banco lento: a ativa que não fala com o banco por dois terços do prazo para de trabalhar, mesmo que não haja outra.

## O que cobre

Tempo sem interface medido por `make kube-standby-check`, em dois nós kind na mesma máquina, com o prazo de 15 segundos:

| O que acontece | O que a reserva faz | Parada medida |
|---|---|---|
| O processo ou o pod morre sem aviso | Assume quando o prazo vence | 16 s |
| O processo trava ou congela | Assume quando o prazo vence. Se ele voltar, não fala com mais ninguém e termina | 16 s |
| A réplica perde a rede | A isolada para sozinha em 10 s, e a outra assume aos 15 | 16 s |
| Atualização, `helm upgrade` | A antiga termina o que está no meio, entrega a vez e sai | 1 a 2 s, sem nada no meio |
| Pod apagado, nó esvaziado (`kubectl drain`) | O mesmo | 1 a 2 s, sem nada no meio |
| O Postgres para por mais de 10 s e volta | A ativa para. Quando ele volta, a reserva espera o prazo inteiro antes de assumir | 17 s depois da volta |

Com trabalho no meio, a troca pedida espera até 15 segundos. Se for a renovação de um login por OAuth, espera por ela, o que pode passar de 1 minuto: cortá-la faria a pessoa conectar a conta de novo.

Num cluster de verdade, some o que o seu ingress leva para perceber a troca.

As sandboxes nem percebem, e as telas reconectam sozinhas. Um terminal que estava aberto na réplica isolada fica mudo por cerca de 30 segundos até perceber, e na travada, por cerca de 45; recarregar a página resolve antes. Um convite encerrado durante a troca continua encerrado. A réplica que perdeu a vez fecha as conexões, termina e volta como reserva.

## O que não cobre

A reserva protege o control plane, e não o resto. Estes são de quem instala:

| Queda | O que acontece | O que fazer |
|---|---|---|
| Postgres | Nada funciona sem ele. Fora por mais de 10 segundos, a ativa para; quando ele volta, uma das duas assume | Postgres com réplica e troca automática. Com réplica assíncrona, as últimas gravações podem se perder na troca |
| OpenBao | A interface abre; contas, variáveis e sandboxes novas falham | OpenBao com réplicas e abertura automática |
| Relay, que tem uma réplica | Terminais e sessões caem e voltam quando o Kubernetes o refaz. O agente continua trabalhando. Se o **nó** dele cai, isso leva alguns minutos | Nós em zonas diferentes não ajudam aqui; uma reserva do Relay está no [roadmap](../architecture/09-roadmap.md) |
| Proxy de saída | As sandboxes ficam sem internet até ele voltar | O mesmo |
| Registry das imagens | Sandboxes ligadas continuam; as novas não baixam a imagem | Um registry externo com réplicas |
| Nó de uma sandbox | A sessão cai, e o que estava na memória se perde. O workspace volta se o volume puder ser montado em outro nó | StorageClass com volumes de rede |
| API do Kubernetes | Quem atende continua atendendo. Se a ativa cair nessa hora, a outra assume e só recebe tráfego quando a API voltar | Plano de controle do cluster com três nós |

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

- `GET /api/readyz` diz o papel de quem respondeu. Sem reserva pronta, a ativa responde `degraded`, com `"standby": "unavailable"`.
- As métricas `remote_agents_active`, `remote_agents_active_since_timestamp_seconds` e `remote_agents_standby_replicas`, e os alertas `RemoteAgentsSemReserva` e `RemoteAgentsNinguemNaVez`: [observabilidade](observabilidade.md).
- Se a réplica que assumiu não consegue encerrar as conexões da anterior com o banco, ela não começa, e os registros dizem quantas faltam. O alerta `RemoteAgentsNinguemNaVez` dispara nesse caso e também numa migração que passa de 2 minutos.
- Nos registros, `control plane na vez` traz o número da vez, e `perdeu a vez`, a réplica que saiu.

O alerta de falta de reserva é o que mais importa: sem ela, tudo funciona, e a próxima queda para a plataforma.

## O que muda no cluster

- Duas réplicas do control plane e duas da interface, em nós diferentes, e um `PodDisruptionBudget` para cada, que deixa sair uma por vez.
- Um control plane travado reinicia em cerca de 40 segundos, e não em 2 minutos.
- O pod da interface usa três `sysctls` de rede (`net.ipv4.tcp_keepalive_*`), que o Kubernetes considera seguros. Se uma política do cluster os proíbe, libere-os.
- O Service `controlplane` só manda tráfego ao pod com o rótulo `remote-agents.active`.
- O control plane passa a poder listar e alterar pods de `ra-control`. Uma `ValidatingAdmissionPolicy` reduz isso a esse rótulo, nas próprias réplicas.
- Nada muda nas políticas de rede.

## Desligar

Volte `highAvailability.enabled` para `false` e aplique. Fica uma réplica, como antes, e dá para [voltar à versão anterior](versoes.md#voltar-atrás), que ignora as duas tabelas a mais no banco.
