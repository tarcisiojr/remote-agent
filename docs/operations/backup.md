# Backup e restauração

Um backup leva o banco e os segredos do cofre para **um pacote cifrado**. Um sem o outro não serve: o banco sozinho perde credenciais e tokens; o cofre sozinho não diz de quem eles são.

```bash
make backup BACKUP_RECIPIENT=age1…                    # backups/remote-agents-<data>.tar.age
make backup-verify FILE=<pacote> IDENTITY=<chave>     # abre e confere, sem restaurar
make restore FILE=<pacote> IDENTITY=<chave>           # restaura num ambiente vazio
```

Os comandos do `make` são para o ambiente do Docker Compose, menos o `backup-verify`: ele só precisa do código e do Docker, e serve a qualquer pacote. Rode-o na máquina em que a chave privada fica. No Kubernetes, a mesma ferramenta roda [num Job](#kubernetes).

## O que entra e o que não entra

| Estado | No pacote | Se perder |
|---|---|---|
| Banco: pessoas, sandboxes, sessões, gatilhos, tarefas, blueprints, memória, temas, configurações e auditoria | Sim | — |
| Segredos no cofre: variáveis de ambiente, tokens de Git, webhooks de aviso e segredos dos provedores de login | Sim, só a versão atual de cada um | — |
| Chaves e configuração | **Não**: o pacote traz a lista, sem os valores | [Guarde à parte](#o-que-guardar-à-parte) |
| Workspaces e home das sandboxes | Não | O trabalho deve ir ao Git. Para copiar um, veja [abaixo](#copiar-o-workspace-de-uma-sandbox) |
| Login do agente (volume por pessoa) | Não | A pessoa entra de novo no agente |
| Workspace dos blueprints salvos de uma sandbox (volumes `ra-tpl-…`) | Não | O blueprint continua na lista, mas sem os arquivos: salve-o de novo, ou copie o volume |
| Imagens dos agentes e dos blueprints, e o registry do cluster | Não | São reconstruídas: instale de novo o agente ou salve uma versão nova do blueprint |
| Usuários do Keycloak do ambiente local | Não | Voltam com o `realm.json`. Um provedor de identidade de verdade tem o próprio backup |

### O que guardar à parte

Num cofre de senhas, longe do pacote:

- **`AGENT_KEY`**: com outra, as sandboxes existentes não reconectam e os webhooks de todos os gatilhos são recusados. Guarde-a no dia da instalação; ela não muda.
- **Chave privada do backup**: sem ela, nenhum pacote abre.
- **Certificado e chave da CA do Relay** (Kubernetes): as sandboxes só confiam na CA com que nasceram.
- **`values.yaml` ou `deploy/compose/.env`**: endereços, login, limites, destinos de rede e catálogo de blueprints.
- **As chaves que destrancam o seu cofre** (`OPENBAO_SEAL_KEY` no ambiente local): servem ao cofre atual. A restauração grava num cofre novo pela API, então não depende delas.

`RELAY_API_TOKEN`, `OPENBAO_TOKEN`, a senha do banco e `OIDC_CLIENT_SECRET` podem ser trocados numa instalação nova.

## Preparar a chave

O pacote é cifrado com o [age](https://age-encryption.org) para uma chave pública. Quem faz o backup só tem a pública: a máquina que copia não consegue abrir o que copiou. Gere o par **em outra máquina**:

```bash
age-keygen -o chave-do-backup.txt      # mostra a chave pública (age1…)
```

Sem o age instalado, use o da imagem da ferramenta, na raiz do código:

```bash
docker build -t remote-agents/backup:dev -f scripts/backup/Dockerfile .
(umask 077; docker run --rm --entrypoint age-keygen remote-agents/backup:dev > chave-do-backup.txt)
```

Guarde o arquivo num cofre de senhas e ponha a pública numa linha `BACKUP_RECIPIENT=age1…` de `deploy/compose/.env`. Para mais de uma pessoa conseguir abrir, separe as chaves públicas por vírgula.

O age garante que o pacote está inteiro e que só o dono da chave o lê, mas **não prova quem o fez**: qualquer um com a chave pública monta um. Restaurar é executar no banco o que está no pacote, então guarde os pacotes onde só o backup escreva.

## Docker Compose

`make backup` copia com a plataforma no ar, para `backups/` (`BACKUP_DIR` muda). Envie o pacote para fora da máquina: no mesmo disco, ele some junto com o resto.

### Restaurar numa instalação nova

1. Baixe o código **na mesma versão** da instalação de origem, ou numa mais nova.
2. Crie `deploy/compose/.env` com a `AGENT_KEY` original e as suas outras configurações. Não suba a plataforma ainda: ela preencheria o banco.
3. `make restore FILE=<pacote> IDENTITY=chave-do-backup.txt`. Ele sobe só o banco e o cofre e restaura.
4. `make up` e [confira](#depois-de-restaurar).

### Voltar um ambiente que já tem dados

```bash
make backup                                            # o estado atual, para poder desistir
docker compose -f deploy/compose/docker-compose.yml --env-file deploy/compose/.env stop controlplane
make restore FILE=<pacote> IDENTITY=chave-do-backup.txt ARGS=--substituir
make up
```

`--substituir` apaga as tabelas e os segredos que houver no destino e põe os do pacote no lugar.

## Kubernetes

### A imagem

A ferramenta precisa do `pg_dump` e do `age` juntos, e nenhuma imagem pronta e confiável traz os dois; por isso o chart não instala o backup. Construa a sua, na tag da versão instalada, e envie ao seu registry:

```bash
docker buildx build --platform linux/amd64 --push -t registry.example.com/remote-agents/backup:$VERSION \
  -f scripts/backup/Dockerfile .
```

Construa outra a cada atualização da plataforma: é pela imagem que a restauração sabe quais migrações o código conhece. Ela traz os clientes do Postgres 17. Para um servidor mais novo, use `--build-arg BASE=postgres:18-alpine`; para restaurar, o servidor precisa ser da mesma versão da ferramenta ou mais novo.

### Credenciais só de leitura

Não reaproveite as do control plane, que podem gravar. No banco:

```sql
CREATE ROLE backup LOGIN PASSWORD '…';
GRANT pg_read_all_data TO backup;
```

No cofre, uma política que só lista e lê o prefixo da plataforma:

```bash
bao policy write remote-agents-backup - <<'P'
path "secret/data/remote-agents/*" { capabilities = ["read"] }
path "secret/metadata/remote-agents/*" { capabilities = ["list"] }
P
bao token create -policy=remote-agents-backup -orphan -period=768h -field=token
```

Cada backup renova esse token. Parado por mais que o período (32 dias, no exemplo), ele expira, e é preciso criar outro.

```bash
kubectl -n ra-control create secret generic remote-agents-backup \
  --from-literal CP_DATABASE_URL='postgres://backup:…@db.example.com:5432/remote_agents?sslmode=verify-full' \
  --from-literal OPENBAO_TOKEN='…'
```

### Agendar

Copie [`scripts/backup/kubernetes/cronjob.yaml`](../../scripts/backup/kubernetes/cronjob.yaml), ajuste o que está marcado com `AJUSTE` e aplique em `ra-control`. Ele cria o CronJob, o volume dos pacotes e a política de rede. Teste na hora:

```bash
kubectl -n ra-control create job --from cronjob/remote-agents-backup backup-agora
kubectl -n ra-control logs -f job/backup-agora
```

### Restaurar

1. Instale o PostgreSQL e o OpenBao, vazios, e crie o Secret `remote-agents` com a `AGENT_KEY` original. Se a plataforma já está no ar, pare o control plane: `kubectl -n ra-control scale deploy/controlplane --replicas 0`.
2. Crie os dois Secrets da restauração. O token e o usuário precisam **gravar** no destino; os do control plane servem.

   ```bash
   kubectl -n ra-control create secret generic remote-agents-restore \
     --from-literal CP_DATABASE_URL='postgres://…' --from-literal OPENBAO_TOKEN='…'
   kubectl -n ra-control create secret generic remote-agents-restore-key --from-file chave=chave-do-backup.txt
   ```

3. Copie [`restore.yaml`](../../scripts/backup/kubernetes/restore.yaml), ajuste e aplique. Ele lê o pacote do volume do CronJob; se o pacote está fora do cluster, ponha-o nesse volume com `kubectl cp` por um pod temporário.
4. Veja o resultado em `kubectl -n ra-control logs job/remote-agents-restore` e apague o que não deve ficar: `kubectl -n ra-control delete secret/remote-agents-restore secret/remote-agents-restore-key job/remote-agents-restore`.
5. Aponte o Secret `remote-agents` para o banco e o cofre restaurados, instale com o chart ou volte o control plane a uma réplica, e [confira](#depois-de-restaurar).

## O que a restauração garante

Ela lê e confere o pacote inteiro **antes** de tocar no destino, e recusa:

- pacote corrompido, incompleto ou cifrado para outra chave;
- pacote de uma versão mais nova que o código, cujas tabelas ele não entenderia;
- banco ou cofre com dados, a não ser com `--substituir`;
- banco com o control plane ainda conectado, mesmo com `--substituir`.

O banco é restaurado numa transação que só vale depois de os segredos estarem no cofre. Se algo falha no meio, ou com Ctrl+C, o banco não muda e os segredos já gravados são desfeitos. Se nem isso for possível, porque o cofre não voltou, a ferramenta lista o que ficou nele; rodar a mesma restauração de novo resolve.

Nada em claro é gravado em disco, em argumento de processo nem em log.

**Entre o banco e o cofre não há transação comum.** O backup copia o banco primeiro: um segredo criado durante a cópia vira uma sobra sem dono, que não atrapalha. Na ordem inversa, haveria registros apontando para segredos que não existem.

## Depois de restaurar

O banco volta ao instante da cópia, e as sandboxes não. Compare as duas listas:

```bash
make backup-sandboxes      # Docker Compose
```

No Kubernetes:

```bash
kubectl -n ra-exec get statefulsets -l remote-agents.sandbox -o jsonpath='{range .items[*]}{.metadata.labels.remote-agents\.sandbox}{"\n"}{end}' | sort > existem.txt
psql "$CP_DATABASE_URL" -Atc 'SELECT id FROM sandboxes' | sort > no-banco.txt
comm -23 no-banco.txt existem.txt    # só no banco
comm -13 no-banco.txt existem.txt    # só no cluster
```

- **Só no banco:** foram apagadas depois da cópia, ou os volumes ficaram na instalação antiga. A interface as mostra, mas elas não voltam a ligar: apague-as por lá.
- **Só no Docker ou no cluster:** nasceram depois da cópia, e a interface não as conhece. Pode haver trabalho nelas: [copie o workspace](#copiar-o-workspace-de-uma-sandbox) antes de apagá-las à mão.

Nada é apagado sozinho. Confira também se uma pessoa consegue entrar e se uma sandbox nova clona um repositório privado: isso prova que o cofre voltou.

## Retenção, envio e teste mensal

Ficam com quem opera:

- **Envio:** copie os pacotes para outro lugar logo depois de criados, por exemplo com `rclone copy backups/ destino:remote-agents`. Eles já estão cifrados.
- **Retenção:** `find backups -name 'remote-agents-*.tar.age' -mtime +30 -delete`, só depois de confirmar que há pacotes novos. Prefira a regra de expiração do armazenamento, com bloqueio contra exclusão.
- **Alerta:** avise se o último pacote tiver mais de dois dias. Um backup que parou não reclama sozinho.
- **Teste, uma vez por mês:** restaure o último pacote numa instalação descartável e entre nela. O `backup-verify` prova que o pacote abre e está íntegro; só a restauração prova que ele serve.

Um arquivo `.remote-agents-….parcial` é um backup morto à força (`kill -9`). Está cifrado e incompleto: apague-o.

## Copiar o workspace de uma sandbox

Com a sandbox suspensa. No Docker:

```bash
docker volume ls --filter label=remote-agents.sandbox=<id>
docker run --rm -v <volume>:/w:ro -v "$PWD:/saida" alpine tar -czf /saida/workspace.tar.gz -C /w .
```

No Kubernetes, tire um `VolumeSnapshot` do PVC, em `ra-exec`, com a classe do seu armazenamento (`kubectl -n ra-exec get pvc -l remote-agents.sandbox=<id>`). A cópia fica **em claro** e pode ter segredos que o agente gravou.

## Abrir um pacote sem a ferramenta

O formato é um tar comum dentro do age. Faça isso num disco em memória, porque o conteúdo sai em claro:

```bash
age -d -i chave-do-backup.txt <pacote> | tar -x
cat banco/* > banco.dump       # pg_restore
less cofre.json manifesto.json
```

## Como é testado

`make backup-check` sobe uma plataforma descartável, cria pessoa, credencial de Git, sandbox e gatilho, faz o backup e o restaura em outra, vazia. Lá, a mesma pessoa entra e o webhook antigo abre uma tarefa que clona o repositório com a credencial restaurada. Ele também prova as falhas acima com um Postgres e um age de verdade. Leva cerca de um minuto e roda no CI.
