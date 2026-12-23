# Limpeza das imagens

Ao salvar uma versão nova de um blueprint, ou ao reinstalar um agente, a plataforma já apaga a imagem anterior, a menos que uma sandbox a use. É assim que sobram imagens: a sandbox que segurava uma delas é apagada depois, e ninguém volta para buscá-la. A limpeza acha essas imagens, mostra quanto ocupam e, se você quiser, as apaga. O porquê das escolhas está no [ADR 0031](../adr/0031-limpeza-das-imagens.md).

## Ligar

Em **Configurações → Segurança → Imagens sem uso**, com a organização escolhida. Só a administração vê e muda.

| Modo | O que faz |
|---|---|
| Desligado (padrão) | Nada. A plataforma nem lista as imagens |
| Só relatar | Uma vez por dia, lista as imagens sem uso e o espaço de cada uma. Não apaga nenhuma |
| Apagar depois de 7 dias sem uso | Além de listar, apaga as que estão na lista há 7 dias seguidos |

Apagar só fica disponível depois do primeiro relatório: leia a lista antes. Voltar para "Só relatar" ou "Desligado" vale na hora, mesmo no meio de uma limpeza. Desligar esquece a lista, e a contagem dos 7 dias recomeça quando você ligar de novo.

A lixeira ao lado de uma imagem a apaga antes da hora.

## O que nunca é apagado

- A imagem em vigor de um blueprint ou de um agente, e a que está sendo construída.
- A imagem com que cada sandbox nasceu, **inclusive as suspensas** e as de reserva dos gatilhos.
- A que um contêiner usa ou monta, mesmo parado, e a que um StatefulSet cita.
- Outro nome do mesmo conteúdo: no registry, apagar um nome leva todos os que têm o mesmo digest.
- As imagens da plataforma, e qualquer nome que ela não reconheça como blueprint ou agente seu.

O uso é conferido de novo antes de cada imagem. Sem conseguir conferi-lo, a plataforma não apaga. A imagem que falha não segura as outras: a tela mostra o motivo, e a limpeza tenta de novo em uma hora. Se alguém copia um blueprint enquanto a imagem dele é trocada, a cópia é desfeita, com um aviso para tentar de novo. Cada passada apaga até 50 imagens; o resto fica para o dia seguinte. A auditoria guarda quem mudou o modo e o que foi apagado.

Para voltar a uma versão antiga de um blueprint, depois, é preciso construí-la de novo.

**Dois control planes no mesmo Docker** precisam de `CP_INSTANCE_ID` diferentes: é pelo rótulo da instância que cada um reconhece as próprias imagens. Sem ele, um relataria como sem uso as imagens do outro.

## O disco do registry do cluster

No Docker, o espaço volta assim que a imagem é apagada. No registry do cluster, não: apagar só tira a referência, e o espaço volta com a coleta de lixo do registry, que precisa dele parado. Para a plataforma cuidar disso, ligue no chart:

```yaml
registry:
  compact:
    enabled: true
```

> **Experimental.** A coleta e o cadeado foram provados num registry 2.8.3 de verdade, mas a parada do Deployment ainda não foi testada num cluster: a permissão, os dois pods no mesmo volume e o `helm upgrade` com o registry parado. Teste antes numa instalação que possa ficar sem o registry.

O control plane passa a poder mudar o número de réplicas do Deployment `registry`, e nada mais. Na tela, escolha **Só quando eu pedir** ou uma hora do dia; nela, o registry só para se houver o que recuperar e se a limpeza não estiver desligada. A pedido, ele para em qualquer modo.

O que acontece:

1. A plataforma espera a hora em que nenhuma imagem está sendo construída, verificada ou apagada, e segura as próximas.
2. O registry vai a zero réplicas e volta a uma. A coleta roda no contêiner `compact`, antes de ele subir.
3. A plataforma confere que o conteúdo apagado sumiu mesmo do disco. Se não sumiu, a tela diz. Depois de duas tentativas seguidas sem o disco voltar, ela não para mais o registry sozinha: veja o motivo e peça por ali.

A recuperação aparece como **não conferida** quando não há como saber: as imagens apagadas só tinham partes divididas com outras, ou o registry não respondeu à pergunta. Isso é comum depois de uma troca de versão, e não quer dizer que falhou. Os registros do contêiner `compact` dizem.

Enquanto ele está parado, as sandboxes ligadas continuam. As novas e as que retomam só esperam se o nó ainda não tiver a imagem. Com a opção ligada, toda partida do registry começa pela coleta, também depois de um `helm upgrade` ou da troca de nó, e por isso demora mais.

Se o control plane cai no meio, religa o registry ao voltar, antes de qualquer outra coisa. O alerta `RemoteAgentsRegistryParado` dispara depois de 15 minutos ([observabilidade](observabilidade.md)).

### Se ele não voltar

```bash
kubectl -n ra-control get pods -l app=registry
kubectl -n ra-control logs deployment/registry -c compact   # a coleta
kubectl -n ra-control logs deployment/registry -c registry
kubectl -n ra-control scale deployment/registry --replicas=1
```

Uma coleta que falha não impede o registry de subir: ele volta com o que já tinha.

### Fazer à mão

Sem a opção, com o registry parado e um pod que monte o volume `registry`:

```bash
registry garbage-collect /etc/docker/registry/config.yml
```

**Nunca use `--delete-untagged`.** A plataforma usa as imagens pelo digest, e essa opção apaga as que não têm mais etiqueta, mesmo em uso, e quebra as imagens de várias arquiteturas.

## Registry externo

Um registry fora da instalação tem a própria retenção: a plataforma não lista nem apaga nada nele, e a tela diz isso. Ao configurá-la, não apague por falta de etiqueta nem por data do último download: uma sandbox suspensa pode precisar da imagem meses depois.

## Depois de restaurar um backup

A limpeza volta desligada e sem lista. O banco restaurado não conhece as sandboxes nem as imagens criadas depois da cópia. Confira as sandboxes ([backup](backup.md)) e ligue "Só relatar" de novo.
