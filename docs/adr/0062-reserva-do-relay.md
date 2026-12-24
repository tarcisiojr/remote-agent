# 0062 — Um Relay de reserva, com a vez pelo control plane

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O [ADR 0058](0058-reserva-do-control-plane.md) deu uma reserva ao control plane e deixou o Relay com uma réplica. É por ele que passam os terminais, os previews e os pedidos dos agentes. Se o nó dele cai, isso para por mais de cinco minutos, com o control plane de pé.

O Relay guarda em memória as sandboxes conectadas, as telas abertas e os acessos cortados. Duas réplicas atendendo juntas teriam cada uma metade das sandboxes, e um acesso cortado numa continuaria valendo na outra. Ele também não fala com o banco, e não deve: é o serviço que as sandboxes alcançam.

## Decisão

**O mesmo mecanismo, com uma vez própria.** Uma réplica atende e a outra espera, com o prazo, a guarda da rede e as regras de relógio do ADR 0058. A opção do chart é a mesma, `highAvailability.enabled`.

**O Relay disputa a vez pelo control plane, e qualquer réplica dele serve, a ativa ou a de reserva.** Cada pedido vai a todas ao mesmo tempo, numa rota interna com o token que os dois serviços já dividem, e vale a primeira que souber responder. As operações são trocas atômicas no Postgres, numa linha só do Relay: não importa quem as leva, nem se chegam duas vezes. Assim, a queda do control plane não tira a vez do Relay, e um nó que cai com os dois ativos conta os dois prazos juntos, e não um depois do outro.

**O control plane leva o tráfego.** O ativo olha a vez a cada meio segundo. Quando ela muda, corta tudo o que tinha aberto com o Relay anterior, passa a falar direto com o endereço do novo e põe nele o rótulo que o Service segue, para as sandboxes. Uma tela presa a um Relay congelado cai na hora e reconecta. Uma réplica de reserva recusa o que chega e fecha a conexão: quem a reusasse para tentar de novo, como as sandboxes fazem, nunca chegaria a quem assumiu.

**Quem assume recebe os acessos cortados junto com a vez.** O control plane registra cada corte no banco antes de pedi-lo ao Relay. Os do último dia chegam com a vez, e os novos, a cada renovação.

**Ninguém assume com um Relay de antes no ar.** Um Relay sem a opção não conhece a vez e atende sempre. Ao tomá-la, o control plane confere no cluster se todos os pods do Relay têm a marca que o chart põe nos que a conhecem, inclusive os que estão terminando. Sem resposta do cluster, ninguém assume: a dúvida pode custar dois Relays. Uma API lenta só adia a tomada, porque a consulta segue por conta própria e vale por 10 segundos.

**As sandboxes voltam aos poucos.** O agentd percebe sozinho um Relay que não responde, sorteia a espera e tenta por um tempo curto. O Relay limita quantas perguntam algo ao control plane ao mesmo tempo, e as que passam disso esperam. Uma sandbox só disputa dois lugares, e nenhuma segura o seu: o pedido é lido antes, com prazo, e o lugar volta quando o control plane responde.

## Alternativas consideradas

- **Só o control plane ativo concede a vez:** a queda dele demora mais que o prazo do Relay, que perderia a vez sem ter nada errado. No nó perdido, uma espera começaria depois da outra.
- **O Relay direto no Postgres:** daria a senha do banco ao serviço que as sandboxes alcançam.
- **`Lease` do Kubernetes:** o Relay não tem conta no cluster, e teria de ganhar uma.
- **Dois Relays atendendo juntos:** exige o roteamento de cada sessão para o Relay certo. Fica para quando um não der conta.
- **Seguir só o Service:** as conexões já abertas com um Relay congelado ficariam presas, e a troca dos destinos leva um tempo que ninguém controla.

## Consequências

- Com o Postgres fora por mais de 10 segundos, o Relay também para, e os terminais com ele. Antes, os já abertos continuavam. Sem banco, a interface já não funcionava.
- Até 4 conexões a mais no Postgres.
- O control plane passa a poder pôr o rótulo também nos pods do Relay. A política de admissão continua recusando qualquer outra mudança.
- O que a pessoa digitou no instante da queda pode se perder. A tela avisa quando algo ficou sem resposta, e nada é enviado de novo sozinho: repetir uma tecla num agente é pior que perdê-la.
- Um Relay que alcança o control plane e não as sandboxes continua na vez, e nada o troca sozinho: ele não sabe distinguir isso de não haver sandbox ligada.
- Se só a rede entre o control plane ativo e o Relay ativo se parte, os dois continuam na vez, porque o Relay a renova pela outra réplica. As telas ficam fora até alguém apagar um dos pods. Trocar sozinho exigiria decidir qual dos dois está isolado.
- Uma máquina virtual pausada, em que os dois relógios param, volta achando que o prazo ainda corre. No control plane, a barreira do banco cobre esse caso. O Relay não tem barreira: até a próxima renovação responder, cerca de 2 segundos, ele ainda se considera na vez. O control plane já cortou as conexões com ele, então isso só alcança as sandboxes que não perceberam a troca.
- Uma sandbox criada antes desta versão mantém o agentd antigo, que só percebe um nó perdido quando o TCP desiste, em alguns minutos.
