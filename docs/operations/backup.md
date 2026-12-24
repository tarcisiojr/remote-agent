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
| Segredos no cofre: as variáveis das pessoas que valem em todos os repositórios, tokens de Git, segredos das aplicações do GitLab e do GitHub, com a chave privada do GitHub App, webhooks de aviso, segredos dos webhooks de saída e dos provedores de login, e a chave que [assina as imagens](seguranca-blueprints.md#a-assinatura) | Sim, só a versão atual de cada um | — |
| Chaves e configuração | **Não**: o pacote traz a lista, sem os valores | [Guarde à parte](#o-que-guardar-à-parte) |
| Workspaces e home das sandboxes | Não | O trabalho deve ir ao Git. Para copiar um, veja [abaixo](#copiar-o-workspace-de-uma-sandbox) |
| [Contas de código conectadas sem token](conectar-por-oauth.md) | Sim, mas **a restauração as deixa paradas**: cada renovação vale uma vez, e a da cópia já foi gasta | O dono abre **Configurações → Contas de código** e conecta de novo; a conta, as sandboxes e os gatilhos são os mesmos |
| [Contas de time por GitHub App](robo-por-github-app.md) | Sim, mas **a restauração as deixa paradas**: duas cópias da plataforma agiriam como o mesmo robô | Quem cuida do time abre **Configurações → Times** e confirma a instalação; a conta, as sandboxes e os gatilhos são os mesmos |
| Tokens de API das pessoas | Sim, mas **a restauração os apaga**: um revogado depois da cópia voltaria a valer | Cada pessoa cria outro e troca nos scripts |
| [Grupos do login ligados a times](grupos-do-login.md) | Sim, mas **a restauração os desliga**, com o grupo de administradores: uma ligação desfeita depois da cópia voltaria a dar o time. Os que vinham por SCIM são apagados, e **quem estava num time por eles sai** | Quem administra confere as ligações de cada provedor e preenche de novo o campo do token, ou escolhe os grupos que o provedor reenviar |
| [Token do SCIM](contas-pelo-provedor.md) e quem o provedor de login mandou | Sim, mas **a restauração apaga o token e bloqueia todas essas pessoas**: uma desligada depois da cópia voltaria a entrar | Quem administra cria outro token e faz o provedor mandar todas de novo. Quem entra pelo provedor antes disso é liberada na hora ([como fazer](contas-pelo-provedor.md#restaurar-um-backup)) |
| [Logins no navegador](login.md) | Sim, mas **a restauração os apaga**: um encerrado depois da cópia voltaria a valer | Todos entram de novo |
| [Segundo fator](segundo-fator.md) das contas com senha | Sim, com a chave cifrada como os outros segredos, mas **a restauração apaga os códigos de recuperação**: um já usado voltaria a valer | Cada pessoa entra com o aplicativo e gera outros. Quem trocou o fator depois da cópia volta ao de antes: se não o tiver mais, alguém o [zera](segundo-fator.md#perdeu-o-celular) |
| [Convites para acompanhar sessões](compartilhar-sessao.md) e as sugestões feitas por eles | Sim, mas **a restauração os apaga**: um encerrado depois da cópia voltaria a valer | O dono convida de novo |
| [Controle de uma sessão](compartilhar-sessao.md#dar-o-controle) dado a outra pessoa | Sim, mas **a restauração o encerra**. Continua registrado quem já conduziu cada sandbox, para os commits dizerem | O dono dá de novo |
| [Trabalhos oferecidos a outra pessoa](compartilhar-sessao.md#passar-adiante), ainda sem resposta | Sim, mas **a restauração os apaga**: um cancelado depois da cópia voltaria a valer | O dono oferece de novo |
| O pedido escolhido ao criar uma sandbox, à espera da primeira sessão ([playbooks](playbooks.md)) | Sim, mas **a restauração o apaga**: um já usado depois da cópia rodaria de novo | Escolha o playbook ao abrir a sessão |
| [Destinos de rede liberados a um blueprint ou a um time](rede.md) e os pedidos | Sim, mas **a restauração os apaga**: um encerrado depois da cópia voltaria a valer. As listas dos blueprints voltam como estavam na cópia | Quem precisa pede de novo; confira as listas |
| [Variáveis de um time ou de um repositório](variaveis.md) | Só os nomes, sem os valores, e **a restauração os apaga**: um segredo apagado ou trocado depois da cópia voltaria a valer | Quem as guardou salva de novo; anote os nomes antes |
| [Servidores MCP](servidores-mcp.md) | Sim, sem o valor dos cabeçalhos, e **a restauração os desliga**: uma credencial trocada ou um servidor apagado depois da cópia voltariam a valer | Quem cuida de cada um o abre, informa os cabeçalhos, ou o segredo do client, e o liga de novo; os que já tinham sido apagados, apague |
| [Conexões das pessoas aos servidores MCP](servidores-mcp.md#login-de-cada-pessoa) | Só o estado, sem os tokens, e **a restauração as apaga**: uma desfeita depois da cópia voltaria a valer | Cada pessoa conecta de novo |
| [Canais de chat e as contas ligadas a eles](conversa-pelo-chat.md) | Sem os segredos, e **a restauração os apaga**: uma ligação desfeita depois da cópia voltaria a valer, e duas cópias da plataforma responderiam pelo mesmo app | Quem administra liga o canal de novo, e cada pessoa, a conta dela |
| [Que variáveis da pessoa as tarefas recebem](variaveis.md#nas-tarefas-de-issues-e-agendamentos), e as liberadas numa sandbox | Sim, mas **a restauração as fecha**: uma tirada depois da cópia voltaria a valer. Vale também para um pacote de antes desta opção | O dono escolhe de novo em cada gatilho e agendamento |
| [Prints do navegador](navegador.md) | Não, nem a lista de onde cada um foi publicado: têm prazo curto, e um que o dono apagou voltaria | O agente tira outros |
| [Gravações de sessões](gravar-sessoes.md) | Não, nem a chave que as abre: uma apagada ou vencida depois da cópia voltaria | Não há como recuperar. Quem quiser guardar uma, baixe-a |
| [De que conta é o login de cada agente](login-dos-agentes.md) | Sim, só os ids. Uma conta que a pessoa tirou depois da cópia volta a ser aceita sem perguntar | Em **Configurações → Login dos agentes**, apague o login se ele não for o seu |
| Login do agente (volume por pessoa) | Não | A pessoa entra de novo no agente |
| Workspace dos blueprints salvos de uma sandbox (volumes `ra-tpl-…`) | Não | O blueprint continua na lista, mas sem os arquivos: salve-o de novo, ou copie o volume. Um que foi [atualizado](manutencao-dos-blueprints.md#atualizar-o-workspace-salvo) depois da cópia aponta para um volume já apagado, mesmo no servidor de origem: salve-o de novo. A restauração desliga essa atualização |
| Imagens dos agentes e dos blueprints, e o registry do cluster | Não | São reconstruídas: instale de novo o agente ou salve uma versão nova do blueprint |
| Usuários do Keycloak do ambiente local | Não | Voltam com o `realm.json`. Um provedor de identidade de verdade tem o próprio backup |

### O que guardar à parte

Num cofre de senhas, longe do pacote:

- **`AGENT_KEY`**: com outra, os webhooks são recusados até cada dono copiar o segredo novo, e as sandboxes existentes podem não reconectar. Guarde-a no dia da instalação e a cada [troca](chave-dos-agentes.md#trocar-a-chave), com a data: cada backup pede a chave da época dele. Se ele foi feito no meio de uma troca, guarde também a `AGENT_KEY_PREVIOUS`.
- **Chave privada do backup**: sem ela, nenhum pacote abre.
- **Certificado e chave da CA do Relay** (Kubernetes): as sandboxes só confiam na CA com que nasceram.
- **`values.yaml` ou `deploy/compose/.env`**: endereços, login, limites, destinos de rede e catálogo de blueprints.
- **As chaves que destrancam o seu cofre** (`OPENBAO_SEAL_KEY` no ambiente local): servem ao cofre atual. A restauração grava num cofre novo pela API, então não depende delas.

`RELAY_API_TOKEN`, `OPENBAO_TOKEN`, a senha do banco e `OIDC_CLIENT_SECRET` podem ser trocados numa instalação nova.

## Preparar a chave

O pacote é cifrado com o [age](https://age-encryption.org) para uma chave pública. Quem faz o backup só tem a pública: a máquina que copia não consegue abrir o que copiou. Gere o par **em outra máquina**:

```bash
age-keygen -o ~/chave-do-backup.txt      # mostra a chave pública (age1…)
```

Gere-a **fora da pasta do código**, para ela não acabar num commit nem numa imagem. Sem o age instalado, use o da imagem da ferramenta, na raiz do código:

```bash
docker build -t remote-agents/backup:dev -f scripts/backup/Dockerfile .
(umask 077; docker run --rm --entrypoint age-keygen remote-agents/backup:dev > ~/chave-do-backup.txt)
```

Guarde o arquivo num cofre de senhas e ponha a pública numa linha `BACKUP_RECIPIENT=age1…` de `deploy/compose/.env`. Para mais de uma pessoa conseguir abrir, separe as chaves públicas por vírgula.

O age garante que o pacote está inteiro e que só o dono da chave o lê, mas **não prova quem o fez**: qualquer um com a chave pública monta um. Restaurar é executar no banco o que está no pacote, então guarde os pacotes onde só o backup escreva.

## Docker Compose

`make backup` copia com a plataforma no ar, para `backups/` (`BACKUP_DIR` muda). Envie o pacote para fora da máquina: no mesmo disco, ele some junto com o resto.

### Depois de atualizar, espere a importação das contas

Ao receber a versão com várias contas de GitLab e GitHub por pessoa, a plataforma [importa as que já existiam](versoes.md#contas-de-código). **Não faça backup enquanto ela não terminar**, no Compose ou no Kubernetes: a cópia do banco e a do cofre são de momentos diferentes, e uma conta importada entre as duas pode faltar no pacote, ou ficar sem o token. O backup de antes da atualização continua valendo.

A importação terminou quando esta consulta ao banco responde `0`:

```sql
SELECT count(*) FROM users WHERE git_import_pending;
```

No Compose:

```bash
docker compose -f deploy/compose/docker-compose.yml --env-file deploy/compose/.env exec postgres \
  sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT count(*) FROM users WHERE git_import_pending"'
```

Se o número não chegar a zero, o motivo está no log do control plane, em `as contas de código antigas ainda não foram importadas`, com o ID de cada pessoa.

### Restaurar numa instalação nova

1. Baixe o código **na mesma versão** da instalação de origem, ou numa mais nova.
2. Crie `deploy/compose/.env` com a `AGENT_KEY` original e as suas outras configurações. Sem ela, o `make restore` para antes de começar. Não suba a plataforma ainda: ela preencheria o banco.
3. `make restore FILE=<pacote> IDENTITY=$HOME/chave-do-backup.txt`. Ele sobe só o banco e o cofre e restaura. Se a `AGENT_KEY` não for a da cópia, ele avisa.
4. `make up` e [confira](#conferir).

### Voltar um ambiente que já tem dados

```bash
make backup                                            # o estado atual, para poder desistir
docker compose -f deploy/compose/docker-compose.yml --env-file deploy/compose/.env stop controlplane
make restore FILE=<pacote> IDENTITY=$HOME/chave-do-backup.txt ARGS=--substituir
make backup-sandboxes                                  # compare e copie os workspaces ANTES de ligar
make up
```

**Não pule a comparação.** Os workspaces não voltam no tempo com o banco: veja [antes de ligar a plataforma](#antes-de-ligar-a-plataforma).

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

Ponha as duas num arquivo, e não na linha de comando, que fica no histórico e na lista de processos:

```bash
(umask 077; ${EDITOR:-vi} ~/backup.env)
#   CP_DATABASE_URL=postgres://backup:…@db.example.com:5432/remote_agents?sslmode=verify-full
#   OPENBAO_TOKEN=…
kubectl -n ra-control create secret generic remote-agents-backup --from-env-file ~/backup.env
rm ~/backup.env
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
   (umask 077; ${EDITOR:-vi} ~/restore.env)   # CP_DATABASE_URL=… e OPENBAO_TOKEN=…, sem aspas
   kubectl -n ra-control create secret generic remote-agents-restore --from-env-file ~/restore.env
   kubectl -n ra-control create secret generic remote-agents-restore-key --from-file chave="$HOME/chave-do-backup.txt"
   rm ~/restore.env
   ```

3. Copie [`restore.yaml`](../../scripts/backup/kubernetes/restore.yaml), ajuste e aplique. Ele lê o pacote do volume do CronJob; se o pacote está fora do cluster, ponha-o nesse volume com `kubectl cp` por um pod temporário.
4. Veja o resultado em `kubectl -n ra-control logs job/remote-agents-restore` e apague o que não deve ficar: `kubectl -n ra-control delete secret/remote-agents-restore secret/remote-agents-restore-key job/remote-agents-restore`.
5. [Compare as sandboxes e copie os workspaces](#antes-de-ligar-a-plataforma) que importam.
6. Aponte o Secret `remote-agents` para o banco e o cofre restaurados, instale com o chart ou volte o control plane às réplicas que ele tinha (uma, ou duas com a [reserva](alta-disponibilidade.md)), e [confira](#conferir).

## O que a restauração garante

Ela lê e confere o pacote inteiro **antes** de tocar no destino, e recusa:

- pacote corrompido, incompleto ou cifrado para outra chave;
- pacote de uma versão mais nova que o código, cujas tabelas ele não entenderia;
- banco ou cofre com dados, a não ser com `--substituir`;
- banco com qualquer outra conexão aberta, mesmo com `--substituir`.

**Pare o control plane você mesmo.** A última recusa só vê o banco de destino: com um banco novo e o cofre em uso, um control plane ligado ao banco antigo passa despercebido, e `--substituir` trocaria os segredos debaixo dele. A ferramenta avisa quando encontra essa combinação, mas não tem como recusá-la.

O banco é restaurado numa transação que só vale depois de os segredos estarem no cofre. Se algo falha no meio, ou com Ctrl+C, o banco não muda e os segredos já gravados são desfeitos. Se nem isso for possível, porque o cofre não voltou, a ferramenta lista o que ficou nele; rodar a mesma restauração de novo resolve. Com `--substituir`, os segredos que não estão no pacote só são apagados no fim, com o banco já valendo: se o cofre cair aí, basta rodar o mesmo comando de novo.

Nada em claro é gravado em disco, em argumento de processo nem em log.

**Entre o banco e o cofre não há transação comum.** O backup copia o banco primeiro: um segredo criado durante a cópia vira uma sobra sem dono, que não atrapalha. Na ordem inversa, haveria registros apontando para segredos que não existem.

## Antes de ligar a plataforma

O banco volta ao instante da cópia, e os containers e workspaces não. Ao ligar, o control plane age sobre eles **pelo que está no banco**. Para ele não apagar trabalho mais novo que a cópia, a restauração já muda o banco:

| Na cópia | No banco restaurado | Sem isso |
|---|---|---|
| Tarefa ainda abrindo | Falha; acione de novo | A sandbox dela seria apagada ao ligar |
| [Tarefa à espera de uma vaga](tarefas-em-espera.md) | Continua na fila, na mesma ordem e com o prazo recomeçado, mas só começa depois que uma pessoa a confirmar em **Configurações > Automação**. Com `--sem-automacao`, ou num pacote de antes da migração 0070, falha | Rodaria duas vezes, se já rodou depois da cópia |
| [Tarefa dividida](tarefas-divididas.md) em andamento | Fica parada, sem as variáveis da pessoa. Só anda depois que quem a criou escolher **Continuar a tarefa**. A proposta de um agente continua à espera da confirmação. Com `--sem-automacao`, é cancelada | As partes trabalhariam de novo, se já terminaram depois da cópia |
| Sandbox sendo apagada | O control plane confere se ela está ligada e mantém | Seria apagada ao ligar |
| Sandbox sendo criada, ou que falhou ao ser criada | Aponta para a que pode já existir. Se não existir, apague-a e crie outra | Retomá-la copiaria o blueprint por cima do workspace |
| Outras sandboxes | O control plane anota se estão ligadas ou suspensas de fato, e os prazos recomeçam | A de uma tarefa concluída poderia ser apagada logo |
| Sandbox avisada de que seria apagada, ou com tudo enviado | Sem data, e com o trabalho como não conferido; o dono é avisado de novo | Seria apagada pelo aviso antigo, com o trabalho feito depois da cópia |
| Reserva de um gatilho | Sandbox comum, que conta no limite da pessoa; o gatilho cria outra | Seria entregue a outra tarefa, com os arquivos da anterior |
| Versão de blueprint em teste, e a sandbox do teste | A versão não vale, e a sandbox sai do banco; salve a versão de novo | A rodada continuaria à espera de uma sandbox que pode não existir |
| [Revisão de MR ou PR](revisor-de-codigo.md) em curso, e a sandbox dela | A revisão não termina, e a sandbox sai do banco; comente no MR ou PR para pedir outra | A plataforma comentaria de novo o que já comentou |
| Revisor ligado num gatilho | Desligado. Ligue-o de novo em **Configurações > Automação** | Voltaria a comentar, mesmo desligado depois da cópia |
| [Correção do CI](correcao-do-ci.md) ligada num gatilho, e a que estava em curso | Desligada; a em curso para, com as tentativas já contadas. Ligue-a de novo no gatilho | Voltaria a acordar o agente, mesmo desligada ou resolvida depois da cópia |
| Atualização do [workspace salvo](manutencao-dos-blueprints.md#atualizar-o-workspace-salvo) de um blueprint | Desligada. Quem edita a confirma de novo, depois de salvar o blueprint | Falharia até parar: o volume que a cópia aponta pode já ter sido trocado |
| Gatilho, agendamento ou tarefa que recebe [variáveis da pessoa](variaveis.md#nas-tarefas-de-issues-e-agendamentos) | Nenhuma, e sem as liberadas na sandbox. O dono escolhe de novo | Voltariam a chegar ao agente, mesmo fechadas depois da cópia |
| Gatilho em que o agente [publica prints](navegador.md#deixar-o-agente-publicar) sozinho | Desligado. Ligue-o de novo no gatilho | Voltaria a publicar, mesmo desligado depois da cópia |
| Bases de repositório (volumes `ra-base-…`) | Esquecidas; são refeitas | A primeira sandbox de cada repositório poderia falhar |

**Isso não substitui a sua conferência.** A sandbox de uma tarefa que a cópia dá como concluída continua com prazo: suspensa, é apagada depois do tempo de **Configurações > Tempos e limites** (7 dias por padrão), com um aviso ao dono pelo menos 7 dias antes, mesmo que alguém a tenha usado depois da cópia. Com a plataforma ainda desligada, compare as duas listas e [copie os workspaces](#copiar-o-workspace-de-uma-sandbox) que importam:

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

- **Só no banco:** foram apagadas depois da cópia, ou os volumes ficaram na instalação antiga. A interface as mostra suspensas e, ao retomar, como **perdidas**. Se o workspace existe em outro lugar, [traga o volume](#recuperar-uma-sandbox-removida-por-fora) antes de retomar; senão, apague-as por lá. Até lá, as tarefas e os agendamentos ligados a elas falham a cada acionamento.
- **Só no Docker ou no cluster:** nasceram depois da cópia, e a interface não as conhece. A plataforma não as apaga nem as usa. Copie o workspace antes de apagá-las à mão.
- **Nas duas:** voltam a aparecer na interface, com o estado real. Copie as que alguém usou depois da cópia.

**Confirme que o Docker ou o Kubernetes responde antes de ligar.** Se ele estiver fora do ar, o control plane anota as sandboxes ligadas como suspensas e não confere de novo.

No Kubernetes, os volumes `ra-base-…` que existirem neste momento ficaram sem dono. São só cache, e podem ser apagados antes de ligar.

**Os workspaces de blueprint trocados ou criados depois da cópia também ficam sem dono**, no Docker e no Kubernetes: a plataforma só apaga os que o banco conhece. Compare os que existem com os que o banco usa, com a plataforma ainda desligada:

```bash
docker volume ls -q --filter name=ra-tpl- | sort > existem.txt
# No Kubernetes: kubectl -n ra-exec get pvc -o name | sed 's#.*/##' | grep '^ra-tpl-' | sort > existem.txt
psql "$CP_DATABASE_URL" -Atc "SELECT template_volume FROM blueprints WHERE template_volume <> ''" | sort > no-banco.txt
comm -23 existem.txt no-banco.txt    # sem dono
comm -13 existem.txt no-banco.txt    # blueprints que precisam ser salvos de novo
```

Um volume sem dono pode ser o workspace mais novo de um blueprint da segunda lista: `ra-tpl-<blueprint>-…`. Para aproveitá-lo, copie-o para o nome que o banco espera antes de apagá-lo.

**Os agendamentos vencidos rodam uma vez, logo ao ligar**, mesmo os que já tinham rodado depois da cópia. Para decidir um por um, restaure com `--sem-automacao` (`ARGS="--substituir --sem-automacao"`):

- os agendamentos voltam pausados; cada pessoa retoma os seus em **Configurações > Automação**;
- as reservas dos gatilhos ficam em zero;
- os [webhooks de saída](../development/webhooks.md) ficam desligados na organização, para a cópia não avisar programas de verdade; o administrador os religa em **Configurações > Webhooks**;
- os gatilhos ganham outro endereço, e os webhooks antigos são recusados. Para religar um, configure o endereço e o segredo novos na origem; um do GitLab precisa ser criado de novo.

A opção não para agentes que já estejam rodando nas sandboxes, nem os prazos que suspendem e apagam sandboxes.

## Conferir

Com a plataforma no ar, veja se uma pessoa consegue entrar e se uma sandbox nova clona um repositório privado: isso prova que o cofre voltou.

**As sandboxes voltam a conectar sozinhas** com a `AGENT_KEY` da cópia, mesmo que tenham renovado o acesso depois dela. Com outra chave, as que renovaram depois da cópia são recusadas e ficam sem conexão. Suspenda cada uma, remova o container (`docker rm`) ou o StatefulSet dela, **sem apagar os volumes**, e retome: o ambiente é [recriado](#recuperar-uma-sandbox-removida-por-fora) com outra credencial.

Avise quem usa **tokens de API**: a restauração apaga todos, porque a cópia não sabe quais foram revogados depois dela. Cada pessoa cria outro em **Configurações > Tokens de API**.

Avise também quem **conecta contas de código sem token**: elas voltam paradas, e o sino e a tela dizem para conectar de novo. A restauração não manda mensagem a ninguém. As contas com token pessoal seguem funcionando. As **contas de time por GitHub App** também voltam paradas, até quem cuida de cada time confirmar a instalação. Se a plataforma de origem ainda está no ar, não confirme nada numa cópia de teste.

Num **teste de restauração com a plataforma de origem ainda no ar**, não conecte essas contas de novo na cópia. Apagar ou mudar uma conta parada pela restauração não toca no servidor de código, mas uma conectada de novo usa a mesma aplicação e o mesmo usuário da origem: apagá-la depois encerra no GitHub a autorização inteira, também a da origem.

Os **prazos dos registros** ([retenção](auditoria.md#por-quanto-tempo-guardar)) voltam em "para sempre", se alguém os tinha mudado: um prazo antigo apagaria registros minutos depois. Defina-os de novo em **Configurações > Retenção de dados**. O que a limpeza apagou depois da cópia volta com ela.

Os **webhooks de saída** voltam ligados, mas o que esperava na fila é descartado: ou já saiu depois da cópia, ou conta o que não vale mais. O que esperava da [auditoria](auditoria.md#entregar-a-um-sistema) aparece no webhook como período que falta no destino. O segredo volta a ser o do momento da cópia: quem o trocou depois dela precisa trocá-lo de novo.

## Retenção, envio e teste mensal

Ficam com quem opera:

- **Envio:** copie os pacotes para outro lugar logo depois de criados, por exemplo com `rclone copy backups/ destino:remote-agents`. Eles já estão cifrados.
- **Retenção:** `find backups -name 'remote-agents-*.tar.age' -mtime +30 -delete`, só depois de confirmar que há pacotes novos. Prefira a regra de expiração do armazenamento, com bloqueio contra exclusão.
- **Alerta:** avise se o último pacote tiver mais de dois dias. Um backup que parou não reclama sozinho.
- **Teste, uma vez por mês:** [restaure numa instalação descartável](#o-teste-mensal). O `backup-verify` prova que o pacote abre e está íntegro; só a restauração prova que ele serve.

Um arquivo `.remote-agents-….parcial` é um backup morto à força (`kill -9`). Está cifrado e incompleto: apague-o.

### O teste mensal

A instalação de teste recebe os **tokens de verdade** de todo mundo. Ligada sem cuidado, ela repete os agendamentos, com agentes que fazem push e comentam em nome das pessoas. Por isso:

1. Use **outra máquina ou outro cluster**, nunca o Docker ou o `ra-exec` da instalação em uso: as sandboxes têm os mesmos nomes, e apagar uma no teste apagaria a verdadeira.
2. No `.env` ou no Secret, use uma `AGENT_KEY` **nova** (`openssl rand -hex 32`). O aviso de que ela não é a da cópia é esperado.
3. Restaure com `--sem-automacao` e, se puder, ligue sem saída para a internet.

   ```bash
   make restore FILE=<pacote> IDENTITY=$HOME/chave-do-backup.txt ARGS=--sem-automacao
   ```

4. Entre, confira se as pessoas, as sandboxes e os segredos estão lá e **não abra tarefas** em repositórios de verdade.
5. Apague a instalação inteira, com os volumes.

## Copiar o workspace de uma sandbox

Com a sandbox suspensa ou, se a plataforma está desligada, parada à mão: `docker stop $(docker ps -q --filter label=remote-agents.sandbox=<id>)`. No Docker:

```bash
docker volume ls --filter label=remote-agents.sandbox=<id>
docker volume inspect <volume> > /dev/null && docker run --rm -v <volume>:/w:ro -v "$PWD:/saida" alpine tar -czf /saida/workspace.tar.gz -C /w .
```

O `inspect` não é enfeite: o `docker run` cria, vazio, o volume que não existe, e a sandbox passaria a abrir sem o código.

No Kubernetes, tire um `VolumeSnapshot` do PVC, em `ra-exec`, com a classe do seu armazenamento (`kubectl -n ra-exec get pvc -l remote-agents.sandbox=<id>`). A cópia fica **em claro** e pode ter segredos que o agente gravou.

## Recuperar uma sandbox removida por fora

Uma limpeza do Docker (`docker container prune`), a troca da máquina ou um StatefulSet apagado leva o ambiente da sandbox, mas não os volumes. Em até 4 minutos sem conexão, ou logo depois de o control plane iniciar, a interface a mostra como **sem ambiente**. **Retomar** a refaz.

| O que sobrou | O que acontece |
|---|---|
| Workspace e home | O código e as conversas voltam |
| Só o workspace | O código volta; as conversas se perderam, e a interface avisa |
| Sem o workspace | A sandbox aparece como **perdida**: a pessoa confere com quem administra e, se o código não estiver em outro lugar, a apaga |

- O volume do login é recriado vazio se faltar: a pessoa entra de novo no agente.
- Para trazer um workspace de uma cópia, crie o volume com o mesmo nome e os rótulos, copie e só então retome pelo menu da sandbox. Retomar antes de a cópia acabar abre o que já chegou. Se já houver um volume com esse nome, veja antes o que há nele; se estiver vazio, apague o container `ra-<id>`, se existir, e o volume. O `docker volume create` não avisa que ele existe, e o que tem o rótulo `remote-agents.born-empty` nasceu vazio no lugar do original: a plataforma continua a tratá-lo como perdido, mesmo que você copie algo para dentro. A interface cita esse volume; se já houver uma cópia nele, tire-a de lá antes de apagar o volume ou a sandbox:

  ```bash
  docker volume create --label remote-agents.sandbox=<id> --label remote-agents.owner=<id da pessoa> ra-ws-<id>
  docker run --rm -v ra-ws-<id>:/w -v "$PWD:/copia:ro" alpine tar -xzpf /copia/workspace.tar.gz -C /w
  ```

  No Kubernetes, o mesmo vale para o PVC, em `ra-exec`. Um que esteja em `Terminating` ainda aparece na lista, mas não serve: a retomada pede para tentar de novo quando ele sumir.
- Se **todas** as sandboxes ligadas somem de uma vez, com os volumes, nenhuma é marcada como perdida. A rotina `lost_containers` passa a falhar, e a auditoria registra. Confira se o control plane está ligado ao Docker ou ao cluster certo (`DOCKER_HOST`, contexto). Com uma sandbox só, não há como distinguir: antes de apagar, confira o mesmo.
  - **É o lugar errado:** corrija a ligação e reinicie o control plane, sem criar sandboxes antes. As criadas depois do primeiro sumiço não contam como prova de que o lugar é o certo, nem as que continuam conectadas mas não existem nele, ou sobre as quais ele ainda não respondeu; mas, se o control plane reiniciar com elas ligadas, passam a contar.
  - **É o lugar certo, e elas se perderam mesmo:** suspenda cada uma. A plataforma confere os volumes e a mostra como perdida; então restaure o workspace ou apague-a.
- Se a retomada diz que **não dá para saber se o volume é o original**, ele pode ter nascido vazio no lugar do antigo, e a plataforma não o apaga. Veja o que há nele, com `docker run --rm -v ra-ws-<id>:/w:ro alpine ls -la /w`, antes de retomar de novo: a tentativa seguinte pode aceitá-lo como está. Por isso, até alguém a retomar pela interface, um gatilho não a retoma, e a tarefa falha com esse motivo. Se estiver vazio, apague o container `ra-<id>`, se existir, e o volume, e restaure a cópia. Se for o certo, apague só o container e retome.
- Um container ou StatefulSet com o nome `ra-<id>` só é aproveitado se tiver o rótulo desta sandbox e, no Docker, também o desta instalação. Um alheio não é tocado, e a retomada falha dizendo isso.
- No Kubernetes, o control plane não lê Secrets: se só o da sandbox foi apagado, ele não percebe. Apague também o StatefulSet `ra-<id>` e retome.
- O Docker dentro da sandbox começa vazio no Kubernetes, porque o disco dele é apagado com o StatefulSet.

Um `docker volume prune -a` apaga também os volumes sem container, e deles não há volta sem uma cópia.

## Abrir um pacote sem a ferramenta

O formato é um tar comum dentro do age. Faça isso num disco em memória, porque o conteúdo sai em claro:

```bash
age -d -i ~/chave-do-backup.txt <pacote> | tar -x
cat banco/* > banco.dump       # pg_restore
less cofre.json manifesto.json
```

## Como é testado

`make backup-check` sobe uma plataforma descartável, cria pessoa, credencial de Git, sandbox e gatilho, faz o backup e o restaura em outra, vazia. Lá, a mesma pessoa entra e o webhook antigo abre uma tarefa que clona o repositório com a credencial restaurada. Ele também prova as falhas acima e os ajustes no banco restaurado, em todas as versões do esquema, com um Postgres e um age de verdade. Leva cerca de um minuto e roda no CI.
