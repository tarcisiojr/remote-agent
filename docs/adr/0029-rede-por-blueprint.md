# 0029 — Rede por blueprint, que só reduz

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O proxy de saída tinha uma lista só, da organização. Um blueprint que lida com dados sensíveis alcançava os mesmos destinos que os outros, e liberar algo para um time liberava para todos. Quem precisava de um destino a mais não tinha como pedir: via uma recusa no terminal e procurava alguém.

Para tratar cada blueprint de um jeito, o proxy precisa saber de que sandbox é cada conexão. Dentro da sandbox manda o agente, muitas vezes como root: nada que ela diga sobre si serve de prova.

## Decisão

- **A sandbox é reconhecida pelo IP de origem da conexão.** O proxy pergunta ao control plane de quem é o endereço, e ele confere com o Docker ou o Kubernetes. Nenhum cabeçalho é lido.
- **A lista do blueprint só reduz.** O alcance é o que está na organização, mais o que foi liberado a este blueprint, e também na lista dele. Não ter lista é usar os destinos da organização; ter uma vazia é não ter nenhum. A API do agente homologado entra sempre, e o git da plataforma não passa por ali.
- **O control plane calcula, e o proxy aplica.** As regras ficam num lugar só, o mesmo que a tela consulta.
- **A lista não fica nos arquivos do blueprint**, nem entra na assinatura da imagem. O agente propõe e edita esses arquivos, e a lista muda sem construir nada: ela vale também para as sandboxes abertas, em até 20 segundos, e corta as conexões que perderam o destino.
- **O agente não amplia a própria rede.** Quando a sandbox troca de blueprint pela ferramenta do agente, ela guarda o alcance que tinha como limite. Ele também não escolhe um blueprint mais aberto para as próximas, e nenhuma ferramenta dele pede destinos.
- **Ampliar pede aprovação.** Uma pessoa pede, com o motivo, e quem administra libera só para aquele blueprint. O prazo padrão é de 90 dias; não ter prazo é uma escolha explícita. Um pedido sem resposta vence em 30 dias. Fechar o destino para a organização encerra as liberações dele.
- **Na dúvida, recusa.** Endereço sem dono, com dois donos ou sem resposta não passa. A última resposta sobre um endereço vale por 5 minutos se o control plane não souber responder.
- **Um reinício não muda a rede de quem já estava conectado.** Os destinos da instalação ficam no proxy e chegam ao control plane na primeira sincronia, em até 15 segundos. Até lá ele responde com um erro, em vez de calcular sem eles: o proxy usa a última resposta, e trocar de blueprint ou mudar uma lista pede para tentar de novo. Uma sandbox que o proxy ainda não conhecia espera essa sincronia para acessar a internet.
- **Quem não usa listas não depende disso.** Sem nenhuma lista, liberação ou limite, o proxy só pergunta de quem é a conexão ao recusar, para mostrar a recusa ao dono da sandbox. Essa pergunta atrasa a recusa em até 1 segundo se o control plane não responder.
- **A plataforma confere se reconhece as sandboxes** pelo tráfego que passa. Se não reconhece, porque há NAT no caminho, a primeira lista é recusada, com o motivo para quem administra.

## O que foi provado

- **Docker:** a origem chega intacta ao proxy. A sandbox roda sem nenhuma capability, então não consegue forjar um pacote. O contêiner que constrói uma imagem aparece na rede sem rótulo, e é tratado como construção; ele tem as capabilities padrão do Docker, inclusive a de forjar pacotes, e poderia usar o que foi liberado a outro blueprint. É mais um motivo para não usar o Docker comum em produção.
- **Kubernetes com Calico** (3.33, em kind): o IP do pod chega intacto pelo Service. Um pod privilegiado usando o IP de outro, inclusive por ARP, não completou nenhuma conexão; com as proteções do Calico desligadas, os pacotes forjados chegaram, então o teste enxerga o problema.
- **MicroVM: é uma inferência.** O descarte acontece na interface do pod, do lado do nó, e não depende do que roda dentro dele. O caso está em `deploy/vm/test-isolation.py`, para quem tem a VM.
- **Outros CNIs não foram testados.** A plataforma percebe NAT; **não percebe** um CNI que aceita origem forjada.

## Alternativas consideradas

- **Uma credencial por sandbox no proxy:** muitos programas não sabem mandá-la, e o agente poderia usá-la noutro lugar ou entregá-la.
- **Um proxy por sandbox ou por blueprint:** mais processos e endereços, e a mesma pergunta continua: quem está do outro lado.
- **NetworkPolicy por blueprint:** trabalha com endereços, não com nomes, e não existe no Docker.
- **A lista no `devcontainer.json`:** o agente a editaria, e cada mudança seria uma versão nova.
- **Manter no proxy o mapa inteiro de endereços:** um mapa atrasado erraria o dono de um endereço reaproveitado. A resposta por endereço vale 2 segundos.
- **Pedir aprovação também para afrouxar dentro da organização:** o destino já é aceito para todos. A auditoria marca com `(afrouxou)`.
- **Aplicar a lista à construção do Dockerfile:** a imagem quase sempre precisa de mais destinos do que o trabalho, e a construção não roda dentro da sandbox.

## Consequências

- **No Kubernetes com root na sandbox, a separação entre sandboxes depende do CNI** de quem instala. O teto da organização continua valendo para todas.
- Com listas em uso, o control plane entra no caminho da rede: uma queda de mais de 5 minutos para os downloads, mas não o terminal.
- Um endereço que passa de uma sandbox para outra em menos de 2 segundos ainda é tratado como o da anterior nesse intervalo. As conexões abertas nele são conferidas de novo em até 20 segundos, e caem se o dono mudou.
- Um blueprint do catálogo que some de uma versão deixa a lista guardada, e ela volta a valer se ele voltar. Enquanto isso, o proxy continua perguntando de quem é cada conexão. Apagá-la sozinha abriria a rede dele numa volta, por exemplo depois de uma pasta de catálogo vazia por engano.
- O control plane lista os pods das sandboxes, no máximo uma vez por segundo: com 200 pods, medimos cerca de 25 ms e 4 MB por listagem.
- Quem administra vê em quais blueprints um destino foi recusado, nunca em qual sandbox ou de quem. Só o dono vê o que foi recusado à dele.
- Como operar: [rede](../operations/rede.md).
