# Acesso das sandboxes e troca da chave

Cada sandbox fala com a plataforma com um token próprio, de vida curta, que ela renova sozinha. A `AGENT_KEY` assina esses tokens e o segredo dos webhooks dos gatilhos. Este guia diz como ajustar o prazo, trocar a chave e o que fazer quando uma sandbox perde o acesso. O porquê do desenho está no [ADR 0020](../adr/0020-acesso-do-agentd.md).

## Prazo do token

Em **Configurações → Tempos e limites → Validade do acesso da sandbox à plataforma**, de 1 minuto a 24 horas. O padrão é 1 hora. Um time pode encurtar o da organização, nunca aumentar. A mudança vale na renovação seguinte de cada sandbox e vai para a auditoria.

Quanto menor o prazo, menos tempo um token copiado serve. Em troca, com a plataforma fora do ar por mais que o prazo, as sandboxes ficam sem acesso até ela voltar; então renovam e reconectam sozinhas.

| Variável | Valor no chart | O que é |
|---|---|---|
| `CP_AGENT_TOKEN_TTL` | `sandboxes.accessTTL` | O prazo de quem nunca o mudou na interface: `1h` |
| `CP_AGENT_BOOT_TOKEN_TTL` | `sandboxes.bootAccessTTL` | Prazo do token inicial, usado só por imagens com um `agentd` que não sabe renovar: `720h` |
| `CP_AGENT_REPEAT_LIMIT` | `sandboxes.accessRepeatLimit` | Renovações seguidas com a mesma credencial, de 1 a 100, até avisar que a sandbox [não guarda a nova](#cortar-uma-cópia-que-não-foi-percebida): `3` |

O token inicial é recusado assim que a sandbox renova pela primeira vez. Quando todas as suas imagens de sandbox e de blueprint forem desta versão ou mais novas, desligue-o com `0`.

## Trocar a chave

Troque a `AGENT_KEY` se ela vazou, ou pela sua rotina. Durante a troca, os dois serviços aceitam a chave nova e a anterior, então nenhuma sandbox é recriada e nenhum webhook é recusado. A interface para por alguns segundos em cada reinício, e os terminais reconectam.

> **Trocou sem a anterior?** O control plane percebe ao subir: recusa os segredos antigos dos webhooks, avisa no log e registra `platform.key_changed` na auditoria. Se a chave vazou, é o que se quer: vá ao passo 2. Se não, mantenha a nova em `AGENT_KEY`, ponha a antiga em `AGENT_KEY_PREVIOUS`, reinicie os dois serviços como no passo 1 e siga daí: os antigos voltam a ser aceitos durante a troca.
>
> A exceção são os gatilhos do GitLab que o log aponta como `não sai da AGENT_KEY de agora`, na primeira partida desta versão. O segredo deles é antigo, ou de uma chave trocada antes dela, e **continua valendo**: se a chave vazou, apague o gatilho e crie outro.

> **Se a chave vazou**, quem a tem pode se passar por qualquer sandbox e acionar qualquer gatilho enquanto a anterior for aceita. Faça os passos 1 a 3 no mesmo dia, sem esperar o token inicial das imagens antigas: retomar essas sandboxes as recria.

### 1. Ponha a chave nova e guarde a anterior

**Docker Compose**, em `deploy/compose/.env`:

```bash
AGENT_KEY=<a nova, de openssl rand -hex 32>
AGENT_KEY_PREVIOUS=<a que estava em AGENT_KEY>
```

```bash
docker compose -f deploy/compose/docker-compose.yml --env-file deploy/compose/.env up -d --no-deps relay
docker compose -f deploy/compose/docker-compose.yml --env-file deploy/compose/.env up -d --no-deps controlplane
docker compose -f deploy/compose/docker-compose.yml --env-file deploy/compose/.env restart web
```

**Kubernetes**, no Secret da plataforma:

```bash
OLD="$(kubectl -n ra-control get secret remote-agents -o jsonpath='{.data.AGENT_KEY}')"
NEW="$(openssl rand -hex 32 | tr -d '\n' | base64 | tr -d '\n')"
kubectl -n ra-control patch secret remote-agents --type merge --patch-file /dev/stdin <<P
{"data": {"AGENT_KEY": "$NEW", "AGENT_KEY_PREVIOUS": "$OLD"}}
P
kubectl -n ra-control rollout restart deploy/relay && kubectl -n ra-control rollout status deploy/relay
kubectl -n ra-control rollout restart deploy/controlplane && kubectl -n ra-control rollout status deploy/controlplane
```

**O Relay vem antes:** o control plane passa a assinar com a chave nova, e o Relay precisa já conhecê-la.

Guarde a chave nova no seu cofre de senhas e faça um [backup](backup.md): os antigos continuam pedindo a chave da época deles.

### 2. Troque o segredo dos webhooks

O segredo de cada gatilho deriva da chave, então mudou. O antigo continua aceito até o passo 3, e depois não vale mais em nenhum gatilho. O dono de cada gatilho abre **Configurações → Automação → URL e token**, copia o segredo novo e o põe no GitLab, no GitHub ou na ferramenta. Quem perder o prazo ainda o vê ali: basta trocá-lo para os eventos voltarem.

Quem ainda usa o antigo aparece no último evento do gatilho e no log do control plane, como `o webhook ainda usa o segredo da chave anterior`. Um gatilho que não recebeu nenhum evento desde a troca não aparece: confira-o à mão.

### 3. Retire a chave anterior

Espere:

- **o prazo do token passar**, para as sandboxes ligadas renovarem com a chave nova (1 hora, por padrão);
- **os webhooks do passo 2.** O que ficar com o segredo antigo passa a ser recusado;
- **as sandboxes de imagens antigas**, que não renovam, se quiser preservar o que foi instalado nelas fora do workspace. O token delas vale até 30 dias. Sem esperar, elas desconectam, e suspender e retomar as recria.

As sandboxes suspensas não precisam de nada: a credencial delas não depende da chave.

Apague `AGENT_KEY_PREVIOUS` do `.env` e repita os três comandos do passo 1. No Kubernetes:

```bash
kubectl -n ra-control patch secret remote-agents --type json -p '[{"op": "remove", "path": "/data/AGENT_KEY_PREVIOUS"}]'
kubectl -n ra-control rollout restart deploy/relay deploy/controlplane
```

**Não faça outra troca antes de terminar esta:** só há lugar para uma chave anterior.

## Quando uma sandbox perde o acesso

| O que aparece | Aconteceu | O que fazer |
|---|---|---|
| "Uma credencial antiga desta sandbox foi usada de novo", e ela está suspensa | Alguém usou uma cópia da credencial, ou a home da sandbox foi apagada com o container no lugar | Veja `sandbox.access_reused` na auditoria e o que rodava nela. Retomar recria o ambiente com outra credencial |
| "O acesso desta sandbox à plataforma tinha vencido ou sido cortado", ao retomar | A imagem é antiga e o token dela venceu, ou a chave dela saiu | Nada: o ambiente já foi recriado |
| `sandbox.access_stale` na auditoria, e a sandbox segue ligada | Alguém tentou uma credencial de antes da última recriação, que não serve mais | Nada na sandbox. Há uma cópia velha em algum lugar: veja o que rodava nela |
| "Esta sandbox não está guardando a credencial nova", e ela segue ligada | O disco está cheio, ou algo tirou a permissão de escrita de `/home/dev/.agent-home/agentd` | Libere espaço ou devolva a permissão: o recado some na segunda renovação. Se desconfia de uma cópia, [corte-a](#cortar-uma-cópia-que-não-foi-percebida) |
| "O ambiente desta sandbox perdeu o acesso à plataforma e está sendo trocado", e ela falhou | A troca do ambiente parou no meio | Retome de novo: a troca continua |
| Ligada, sem conexão, com uma imagem antiga | O token de 30 dias venceu com ela ligada | Suspenda e retome |
| Várias sem conexão logo depois de trocar a chave | O Relay e o control plane estão com chaves diferentes | Confira se os dois reiniciaram com as mesmas `AGENT_KEY` e `AGENT_KEY_PREVIOUS` |
| Várias recusadas sem troca de chave | O relógio do Relay e o do control plane diferem em mais de 30 segundos | Acerte os relógios |

Recriar o ambiente mantém o código, a home e as conversas. O que foi instalado fora deles se perde.

## Cortar uma cópia que não foi percebida

Se a sandbox não consegue gravar a credencial nova, ela segue com a atual, e uma cópia que faça o mesmo não é distinguida dela. A plataforma avisa depois de 3 renovações assim, cerca de duas horas com o prazo padrão: o recado aparece na sandbox, o dono recebe um aviso no canal dele e a auditoria registra `sandbox.access_repeated`. O log do container diz o motivo, em `a credencial nova não foi guardada; a anterior continua em uso`.

Pode ser só o disco cheio ou a permissão da pasta. Se você desconfia de uma cópia:

1. **Suspenda a sandbox.** Enquanto ela estiver suspensa, a cópia não renova.
2. **Remova o container** (`docker rm`) ou o StatefulSet dela, **sem apagar os volumes**.
3. **Retome.** O ambiente é recriado com outra credencial. Se a cópia ainda for usada, a sandbox é suspensa por reuso: retome mais uma vez, e a cópia não serve mais.

Suspender e retomar sem o passo 2 não adianta: o container volta com a mesma credencial. O que estava na home e no workspace continua lá, inclusive o que tiver feito a cópia. Na dúvida, apague a sandbox.

## Ao apagar, suspender ou bloquear

O acesso cai na hora: o Relay recusa os tokens já emitidos e fecha as conexões, e o git e as ferramentas passam a ser recusados. O que já estava em andamento neles termina. **Se o Relay reiniciar, ele esquece essas revogações.** Um token copiado antes volta a abrir conexão com ele até vencer, no máximo o prazo configurado mais 30 segundos; o git e as ferramentas continuam recusados. Se o Relay não responder na hora da revogação, o limite é o mesmo, e o log do control plane avisa.
