# Rede das sandboxes

Uma sandbox só sai para a internet pelo proxy da plataforma, e ele só abre os destinos liberados. São três camadas:

| Camada | Quem decide | O que faz |
|---|---|---|
| Organização | Quem administra, em **Configurações → Rede**, e a instalação | O máximo para todas as sandboxes |
| Liberado a um blueprint | Quem administra, a pedido de alguém | Acrescenta um destino só naquele blueprint, em geral com prazo |
| Lista do blueprint | Quem cuida do blueprint, no editor | Só reduz: vale o que está nela e numa das duas de cima |

Ficam de fora das listas a API dos agentes homologados, que toda sandbox alcança, e o git que passa pela plataforma, que tem as [regras dele](repositorios.md). O porquê do desenho está no [ADR 0029](../adr/0029-rede-por-blueprint.md).

## Restringir um blueprint

Em **Configurações → Blueprints**, abra o blueprint e, em **Rede**, escolha **Só estes destinos**. O campo sugere o que ele alcança; `*.exemplo.com` vale para os subdomínios. Uma lista tem até 50 destinos e pode ficar vazia: as sandboxes só falam com o agente e com o git da plataforma.

- **Vale também para as sandboxes abertas**, em até 20 segundos, e corta as conexões que perderam o destino.
- Um destino que a organização não libera fica guardado, sem efeito, até ser liberado.
- Ao salvar, a tela avisa do que costuma faltar: `sum.golang.org` em projetos Go, e o servidor de git, para quem não tem conta de código.
- O [teste de uma versão](manutencao-dos-blueprints.md) usa a mesma lista. As versões novas, também as automáticas, não mudam a lista.
- O Dockerfile continua sendo construído com os destinos da organização.
- Duplicar um blueprint, ou salvar outro a partir de uma sandbox dele, leva a lista junto. Apagar o blueprint não abre a rede das sandboxes que ele deixou.

**Trocar de blueprint não amplia.** Se o agente continua o trabalho numa sandbox de outro blueprint, ela guarda o alcance que tinha. Para usar a rede do blueprint novo, crie uma sandbox nele.

## Pedir um destino

Quando a rede recusa algo, o terminal diz por quê, e a sandbox mostra **Destinos recusados**, na barra lateral e no menu dela. Só o dono vê, e cada destino traz o próximo passo:

| Situação | O que fazer |
|---|---|
| A organização não libera | **Pedir liberação**, com o motivo |
| A lista do blueprint não inclui, e você cuida dele | **Incluir na lista** |
| A lista não inclui, e outra pessoa cuida dele | Falar com ela |
| A sandbox veio de um blueprint mais restrito | Criar uma sandbox nova |
| O nome aponta para a [rede interna](#destinos-na-rede-interna) e só um curinga o libera | Se for da empresa, pedir a quem administra que libere o **nome completo** em **Configurações → Rede** |
| O nome está liberado, mas aponta para a [rede interna](#destinos-na-rede-interna) | Falar com quem administra; pedir liberação não resolve |

Quem administra recebe um aviso e responde em **Configurações → Rede**, em **Pedidos**. A liberação vale só para aquele blueprint, por 7, 30 ou 90 dias ou sem prazo, e começa a valer sem reiniciar nada. A tela avisa quando o destino recebe arquivos de qualquer pessoa: código e dados podem sair por ele.

- O pedido sem resposta vence em 30 dias. Cada pessoa tem até 20 à espera.
- Sete dias antes de uma liberação vencer, quem pediu e quem administra são avisados.
- **Liberados por blueprint** lista o que está valendo, e dá para encerrar a qualquer momento.
- Liberar o destino para toda a organização responde os pedidos dele. Fechá-lo encerra também o que foi liberado a blueprints.
- O agente não pede nem aprova: não há ferramenta para isso, e um token de API não serve.

Tudo vai para a auditoria. A mudança que deixou um blueprint alcançar mais aparece marcada com `(afrouxou)`.

## Destinos na rede interna

Um destino liberado pode apontar para dentro da sua rede, de propósito, como o git da empresa, ou por alguém que controla o DNS dele. Por isso o proxy confere também o endereço, na hora de conectar:

| O nome leva a | O que acontece |
|---|---|
| Um endereço da internet | Passa |
| Uma faixa privada (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, `fc00::/7`) | Passa se o destino foi liberado pelo **nome exato** (`git.example.com`). Por um curinga (`.example.com`), só com a faixa declarada |
| Outra faixa reservada, como `198.18.0.0/15` | Só com a faixa declarada |
| A própria máquina, link-local, metadados de nuvem ou as redes em que o proxy está | Nunca |

Para o git interno, libere o nome exato. Se são muitos nomes, declare a faixa, separando várias por vírgula:

| Instalação | Onde |
|---|---|
| Compose | `EGRESS_ALLOWED_CIDRS=10.20.0.0/16` em `deploy/compose/.env`, e `make up` |
| Chart | `egress.allowedCIDRs`, que também abre a NetworkPolicy. Ela barra as faixas de `egress.blockedCIDRs` mesmo para um nome exato |

Declare só a rede dos destinos. A maior faixa aceita é `/8` em IPv4 e `/48` em IPv6; com uma inválida, o proxy não inicia e diz qual é. O nome exato que conta é o de quem administra: incluí-lo na lista de um blueprint não abre a rede interna.

O dono da sandbox lê que o nome aponta para a rede interna, sem o endereço. Quem administra acha o endereço e o motivo no registro do proxy, em `decisao=denied_internal_address`. O porquê está no [ADR 0032](../adr/0032-endereco-dos-destinos-liberados.md).

## O que a rede precisa garantir

O proxy reconhece a sandbox pelo endereço de onde vem a conexão. No Docker, não há o que configurar. No Kubernetes, confira duas coisas:

1. **O IP do pod chega ao proxy sem NAT.** A plataforma confere isso sozinha, pelo tráfego. Se não reconhece as sandboxes, **Configurações → Rede** avisa, e não dá para criar listas.
2. **O CNI descarta pacotes com a origem de outro pod.** Isto a plataforma **não** percebe. Importa quando a sandbox tem root de verdade, como nas que têm Docker: sem o descarte, uma usaria os destinos de outra. Testamos com o Calico na configuração padrão. Com outro, rode `deploy/vm/test-isolation.py` antes de confiar nas listas.

## Quando algo não funciona

| Sintoma | O que olhar |
|---|---|
| "A plataforma não reconheceu esta conexão" no terminal | O control plane, o Docker ou a API do Kubernetes não responderam, ou há outro contêiner no mesmo endereço. Veja `remote_agents_egress_caller_lookups_total` em [observabilidade](observabilidade.md) |
| "O proxy não reconhece as sandboxes pela rede" | NAT entre as sandboxes e o proxy, ou o proxy de uma versão anterior. As listas que já existem recusam tudo até resolver |
| O control plane ficou fora | Com listas em uso, cada sandbox segue com os destinos que tinha por 5 minutos; depois, a internet dela para. Sem listas, nada muda |
| "Ainda não recebeu os destinos da rede" | O control plane acabou de iniciar, e o proxy manda os destinos em até 15 segundos. Se continuar, o proxy está parado ou não alcança o control plane |
| Liberei e continua recusado | Espere 20 segundos. Depois, veja se a lista do blueprint inclui o destino: a tela diz quando não inclui |
| "Aponta para um endereço da rede interna" | O motivo está no registro do proxy. Se o destino é seu, veja [destinos na rede interna](#destinos-na-rede-interna); se não é, alguém o apontou para dentro |
| O programa ignora o proxy | A sandbox não tem outra saída. Configure-o para usar `HTTPS_PROXY` |
