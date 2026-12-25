# Versões

Como instalar, conferir, atualizar e lançar uma versão do Remote Agents. O que muda em cada uma está no [CHANGELOG](../../CHANGELOG.md).

## O que é publicado

| Item | Endereço |
|---|---|
| Chart Helm | `oci://ghcr.io/tarcisiojr/charts/remote-agents` |
| Imagens `controlplane`, `relay`, `egress`, `web`, `sandbox`, `dockerd` e `web-editor` | `ghcr.io/tarcisiojr/remote-agents/<imagem>:<versão>` |

As imagens são para `linux/amd64` e `linux/arm64`. O chart publicado aponta cada uma **por digest**: conferir o chart basta para saber exatamente o que vai rodar. Não há tag `latest`.

**As imagens dos agentes não são publicadas.** O Claude Code é software proprietário, que o projeto não pode redistribuir; a do OpenCode segue a mesma regra, porque a plataforma não privilegia um agente. [Construa as suas](#imagens-dos-agentes).

As imagens publicadas só levam software livre: Debian e Alpine, os binários do Docker, o mise, o nginx e o código deste repositório. A `dockerd` e a `sandbox` incluem programas sob GPL, sem alteração; o código-fonte deles está nos repositórios do [Debian](https://snapshot.debian.org) e do [Alpine](https://gitlab.alpinelinux.org/alpine/aports). A `web` leva também o [`ra-editor`](editor.md), o programa para a máquina das pessoas, coberto pela mesma assinatura. A `web-editor` leva o [editor no navegador](editor-no-navegador.md): o code-server (MIT), as extensões de Go e Python (MIT) e de Java (EPL-2.0, com um Java sob GPL-2.0 com a Classpath Exception), sem alteração além da retirada de partes, e o gopls (BSD). Os avisos estão na pasta `licenses` dela, com o endereço de cada código-fonte.

### Compatibilidade

As versões seguem o [SemVer](https://semver.org/lang/pt-BR/). A promessa cobre os valores do chart, a API REST e os dados guardados.

- **Em `0.x`**, uma versão menor (`0.1` → `0.2`) pode quebrar qualquer um deles, e o CHANGELOG diz o que fazer. Uma correção (`0.1.0` → `0.1.1`) não quebra. Atualize uma versão menor de cada vez.
- **A partir de `1.0`**, só uma versão maior quebra.
- **Candidatas** (`0.2.0-rc.1`) servem para testar. O Helm só as instala com `--version` explícito.

## Conferir a assinatura

Chart e imagens são assinados com o [cosign](https://docs.sigstore.dev/cosign/system_config/installation/), sem chave: a assinatura prova que o arquivo saiu do workflow `release.yml` deste repositório, naquela tag.

```bash
VERSION=0.12.0
cosign verify ghcr.io/tarcisiojr/charts/remote-agents:$VERSION \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity "https://github.com/tarcisiojr/remote-agents/.github/workflows/release.yml@refs/tags/v$VERSION"
```

A 0.1.0 foi assinada quando o repositório se chamava `remote-agent`: para ela, tire o `s` final do nome na identidade.

Troque o endereço para conferir uma imagem, como `ghcr.io/tarcisiojr/remote-agents/sandbox:$VERSION`. Se o comando falhar, não instale. Para o cluster recusar sozinho o que não estiver assinado, ligue a [conferência no cluster](assinatura-no-cluster.md).

A lista de componentes (SBOM) e a proveniência acompanham cada imagem, cobertas pela mesma assinatura:

```bash
docker buildx imagetools inspect ghcr.io/tarcisiojr/remote-agents/sandbox:$VERSION --format '{{ json .SBOM }}'
docker buildx imagetools inspect ghcr.io/tarcisiojr/remote-agents/sandbox:$VERSION --format '{{ json .Provenance }}'
```

## Instalar

Prepare antes o cluster, os segredos e os valores: [instalação com Helm](../architecture/08-implantacao.md#instalação-com-helm). Guarde os valores num arquivo seu; ele será usado também nas atualizações.

```bash
helm upgrade --install remote-agents oci://ghcr.io/tarcisiojr/charts/remote-agents \
  --version $VERSION -n ra-control -f values.yaml --wait
```

### Imagens dos agentes

Sem elas, uma sandbox só tem agente se a imagem do blueprint já trouxer um. Na raiz do código, na tag da versão:

```bash
REGISTRY=registry.example.com/remote-agents
for agent in claude opencode; do
  docker buildx build --platform linux/amd64 --push -t $REGISTRY/agent-$agent:$VERSION \
    -f deploy/images/agent-$agent.Dockerfile .
done
```

Use a arquitetura dos seus nós e um registry **privado**: publicar a imagem do Claude Code seria redistribuí-lo. Depois, aponte-as nos seus valores:

```yaml
images:
  pullSecret: registry # se o registry pede senha; crie o Secret nos dois namespaces
  agents:
    claude: registry.example.com/remote-agents/agent-claude:0.12.0
    opencode: registry.example.com/remote-agents/agent-opencode:0.12.0
```

O cluster precisa do recurso `ImageVolume` ligado.

O [navegador das sandboxes](navegador.md#oferecer-na-instalação) é opcional e também é você que o constrói (`images.browser`).

### Com o registry do cluster

Com `sandboxes.docker`, a política de admissão só aceita agentes vindos do registry do cluster; com `registry.enabled`, o build de blueprints também precisa achar nele a imagem base. O registry não aceita acesso de fora: copie por um encaminhamento de porta, com o [oras](https://oras.land/docs/installation).

```bash
kubectl -n ra-control port-forward svc/registry 5000:5000 &
oras cp -r --to-plain-http ghcr.io/tarcisiojr/remote-agents/sandbox:$VERSION localhost:5000/remote-agents/sandbox:$VERSION
oras cp -r --to-plain-http registry.example.com/remote-agents/agent-claude:$VERSION localhost:5000/remote-agents/agent-claude:$VERSION
```

O `-r` leva também a assinatura.

Nos valores, use o endereço do registry dentro do cluster (`registry.clusterIP` e `registry.port`):

```yaml
images:
  sandbox: 10.43.250.250:5000/remote-agents/sandbox:0.12.0
  agents:
    claude: 10.43.250.250:5000/remote-agents/agent-claude:0.12.0
```

Na primeira instalação o registry ainda não existe: instale, copie as imagens e só então crie sandboxes.

## Atualizar

1. **Leia o CHANGELOG** entre a sua versão e a nova, e [confira a assinatura](#conferir-a-assinatura).
2. **Faça um [backup](backup.md)**, com a ferramenta da versão instalada, e [verifique-o](backup.md#o-que-a-restauração-garante). As migrações rodam sozinhas quando o control plane novo inicia e só andam para a frente: sem o backup, não há como voltar.

   ```bash
   kubectl -n ra-control create job --from cronjob/remote-agents-backup antes-de-atualizar
   ```

   Ele é consistente mesmo com a plataforma no ar, mas voltar a ele perde o que veio depois: faça-o logo antes de atualizar. Os arquivos ficam nos volumes das sandboxes, em que a atualização não mexe.
3. **Anote a imagem do Docker em uso**, se `sandboxes.docker` estiver ligado:

   ```bash
   helm -n ra-control get values remote-agents --all -o json | jq -r .images.dockerd
   ```

   As sandboxes existentes continuam nela, e a política de admissão só aceita a da versão nova. Sem incluí-la nos seus valores, uma sandbox com Docker que esteja suspensa não volta:

   ```yaml
   images:
     previousDockerd:
       - ghcr.io/tarcisiojr/remote-agents/dockerd:0.12.0@sha256:…
   ```

   Tire a entrada quando nenhuma sandbox a usar mais.
   Com a [assinatura conferida no cluster](assinatura-no-cluster.md), o endereço de uma imagem que as sandboxes ainda usam precisa continuar nos valores.
4. **Atualize** com o comando de [instalar](#instalar) e a versão nova. Não use `--reuse-values`: ele manteria as imagens da versão antiga. As imagens dos agentes e as copiadas para o registry do cluster também precisam da versão nova.
5. **Confira** a interface e uma sandbox nova.

Se o control plane não subir, veja o motivo com `kubectl -n ra-control logs -l app=controlplane --prefix --tail 50`. Uma migração que falha é desfeita inteira, junto com as que rodaram antes dela na mesma subida.

### Migração demorada

A interface só responde depois que todas as migrações terminam, e elas rodam numa transação só. O chart dá 60 minutos para isso; quem passa do prazo é reiniciado, a migração é desfeita e recomeça do zero, sem nunca acabar. Num banco grande:

- aumente `controlplane.startupMinutes` antes de atualizar;
- dê ao Helm um prazo igual ou maior, com `--timeout 90m`, por exemplo. O dele, de 5 minutos por padrão, só encerra a espera do comando: a migração continua no cluster;
- acompanhe pelo Postgres, em `pg_stat_activity`, antes de concluir que travou.

### Contas de código

A versão que traz várias contas de GitLab e GitHub por pessoa importa as que já estavam conectadas quando o control plane inicia. **Faça o backup antes**: depois de copiar cada token, ela apaga o do formato antigo, que é o único que uma versão anterior lê.

Se o cofre não responder, a plataforma sobe assim mesmo e tenta de novo a cada 30 segundos. Até terminar, sandboxes e gatilhos antigos respondem que as contas ainda estão sendo importadas, e o log repete `as contas de código antigas ainda não foram importadas`. O segredo ilegível de uma pessoa não segura as outras. Veja em [Backup](backup.md#depois-de-atualizar-espere-a-importação-das-contas) como saber se terminou, antes de fazer o próximo. Se o motivo for um 404 do cofre, confira o `CP_OPENBAO_URL` e se o motor KV v2 está em `secret/`.

### Conectar sem colar token

A versão que traz as [aplicações do GitLab e do GitHub](conectar-por-oauth.md) não muda nada até alguém cadastrar uma: as contas seguem com o token que têm. Na API, `DELETE /connections/{id}` passa a responder 200 com `revocation`, e não mais 204 sem corpo.

Se houver um proxy ou Ingress na frente da interface, tire `/api/auth/connection` do registro dele antes de cadastrar a primeira aplicação.

### Repositórios liberados

A versão que traz as [listas de repositórios](repositorios.md) não muda nenhum acesso: a organização, os times e as contas que já existem ficam em "todos". Na API, `POST /connections` passa a exigir `repositories`: um script que conecta contas precisa mandar `{"all": true, "only": []}` para continuar como antes.

### Políticas de segurança

A versão que traz as [políticas de segurança](politicas-de-seguranca.md) não muda nada para quem já usa: a proteção do branch padrão vem desligada numa instalação que já tem pessoas, e **Configurações → Segurança** avisa. Antes de ligá-la, confira se o token de cada conta de código [lê o projeto](politicas-de-seguranca.md#o-que-o-token-precisa).

### Segurança das imagens

A verificação das imagens de blueprints e agentes chega ligada, mas só avisa: numa instalação que já tem pessoas, nada é impedido até a organização escolher em **Configurações → Segurança**. As imagens que já existem são assinadas na primeira partida, uma única vez.

- Deixe 8 GB livres para a base de falhas, ou desligue o verificador.
- Só ligue `sandboxes.requireDigest` quando não houver mais sandboxes criadas antes da atualização: elas deixariam de retomar.

O [guia](seguranca-blueprints.md) explica as regras, a base sem internet e a troca da chave.

### Sugestões em sessões compartilhadas

Os convites que já existem continuam só para ver. A regra **Deixar sugerir** vem ligada, e quem convida escolhe o nível: para que ninguém possa, desligue-a em **Configurações → Times**. Nas sandboxes que já existem, o dono só copia o texto; aceitar com um clique vale nas criadas a partir desta versão.

### Mudanças e anexos em sessões compartilhadas

Os convites que já existem continuam só com a tela. A regra **Deixar mostrar as mudanças** vem ligada, e cada dono ainda escolhe para quem: para que ninguém possa, desligue-a em **Configurações → Times**. A dos anexos vem desligada. Nas sandboxes que já existem, os anexos não podem ser mostrados; é preciso criar outra.

### Acesso das sandboxes

A versão que traz o [token de vida curta](chave-dos-agentes.md) não desconecta ninguém. As sandboxes que já existem têm um `agentd` antigo, que não renova, e continuam com o token de 30 dias com que nasceram:

- Vencido o token de uma **suspensa**, retomá-la recria o ambiente sozinho. O código, a home e as conversas ficam; o que foi instalado fora deles se perde, e a pessoa é avisada.
- Vencido o de uma **ligada**, ela aparece sem conexão: suspenda e retome.
- Uma que já não conectava por causa disso volta do mesmo jeito.
- Os blueprints com Dockerfile usam o `agentd` da base com que foram construídos. Salve uma versão nova deles para as próximas sandboxes renovarem.

Atualize o Relay e o control plane juntos, como o chart e o Compose fazem.

### Agentes com a mesma pasta de estado

Antes, dois agentes com a mesma variável da pasta de estado (`stateEnv`, como `ACME_HOME`) dividiam uma pasta só, e o login de um servia ao outro. Agora cada um tem a sua:

- Confira se cada um tem o próprio comando de login em **Configurações → Agentes homologados**. Sem ele, não há como entrar no que perdeu o login do outro.
- Cada pessoa entra de novo no agente que ficou com a pasta vazia, por **Nova sessão → "&lt;agente&gt;: entrar"**.

Se dois agentes homologados têm também o mesmo comando, as sandboxes criadas antes da atualização recusam sessões, gatilhos e tarefas agendadas com eles, porque não sabem separá-los. Recusam também a cópia quando o original foi desligado, porque ele continua montado nelas. Crie uma sandbox nova. Se ela também recusar, o blueprint usa a imagem base antiga: salve uma versão nova dele.

### O que acontece com as sandboxes em uso

- A interface fica fora por alguns segundos, porque control plane e Relay têm uma réplica cada. Os agentes continuam trabalhando, e os terminais reconectam. Com [reserva](alta-disponibilidade.md), a troca é mais curta.
- Cada sandbox **mantém a imagem com que nasceu**, inclusive ao suspender e retomar. Só as novas usam a imagem nova. Para levar uma correção de segurança a todas, recrie-as depois de enviar o trabalho ao Git. A exceção é a [recuperada](backup.md#recuperar-uma-sandbox-removida-por-fora), que volta com a imagem atual do blueprint.
- Blueprints com Dockerfile continuam na base antiga até alguém salvar uma versão nova deles, ou até a próxima [atualização automática](manutencao-dos-blueprints.md#atualizar-automaticamente), se estiver ligada.
- Não apague do registry as imagens antigas enquanto houver sandbox que as use.

## Voltar atrás

O control plane antigo **não inicia** num banco já migrado por uma versão mais nova, porque poderia gravar dados errados: ele termina com erro, diz qual é a última migração do banco e não muda nada nele. Se a versão nova não trouxe migração, basta instalar a anterior. Se trouxe, volte com o backup, que devolve o banco e o cofre ao mesmo instante.

1. Faça outro backup, do estado atual, para poder desistir da volta.
2. Pare o control plane: `kubectl -n ra-control scale deploy/controlplane --replicas 0`.
3. Crie um banco novo e vazio, para não perder o atual, e [restaure nele](backup.md#restaurar) o pacote de antes da atualização. O cofre é o mesmo e tem segredos, então o Job precisa de `--substituir`, que troca os atuais pelos do pacote. Confirme antes que o control plane parou: com o banco novo, a ferramenta não consegue perceber que ele ainda usa o cofre.
4. **Antes de ligar**, [compare as sandboxes e copie os workspaces](backup.md#antes-de-ligar-a-plataforma) usados depois da cópia. O control plane age sobre eles pelo que diz o banco antigo e, com o tempo, apaga a sandbox de uma tarefa que a cópia dá como concluída.
5. Aponte `CP_DATABASE_URL`, no Secret `remote-agents`, para o banco novo e instale a versão anterior:

   ```bash
   helm upgrade remote-agents oci://ghcr.io/tarcisiojr/charts/remote-agents --version <anterior> -n ra-control -f values.yaml --wait
   kubectl -n ra-control scale deploy/controlplane --replicas 1   # com a reserva ligada, 2
   ```

O que foi criado depois da cópia some do banco, mas não do cluster: [ache as sandboxes sem par](backup.md#antes-de-ligar-a-plataforma) e apague à mão, em `ra-exec`, as que não têm trabalho a salvar.

### Quando o control plane recusa o banco

Ao iniciar, ele compara as migrações aplicadas com as suas, antes de aplicar qualquer uma.

| O log diz | Aconteceu | O que fazer |
|---|---|---|
| "o banco foi migrado por outra versão da plataforma" | O banco tem uma migração que esta versão não conhece | Instale a versão que o migrou, ou [volte com o backup](#voltar-atrás) |
| "o conteúdo de … mudou depois de aplicado neste banco" | O arquivo da migração não é o que rodou no banco: um dos dois veio de um código alterado | Instale uma versão publicada. Se o erro continuar, foi o banco que recebeu a migração alterada: restaure um backup de antes dela |

Não há opção para ignorar a conferência: o esquema que o código espera e o do banco seriam diferentes, e o estrago só apareceria no uso. Bancos migrados antes de ela existir são aceitos, e o conteúdo das migrações passa a ser conferido a partir da primeira subida.

## Lançar uma versão

Quem mantém o projeto publica criando uma tag. Num fork, o mesmo workflow publica no registry do dono do fork; troque também o endereço das imagens em `values.yaml`.

### Antes da primeira tag

A assinatura prova que o arquivo saiu do `release.yml` numa tag `v*`, e não que a tag veio da `main`: quem confere isso é o próprio workflow. Sem as travas abaixo, qualquer pessoa com permissão de escrita poderia criar uma tag num commit fora da `main`, com o workflow alterado, e publicar com a assinatura oficial. **As duas são obrigatórias**, em **Settings** do repositório:

1. Uma regra (*ruleset*) para as tags `v*` que deixe só quem lança versões criá-las, movê-las e apagá-las.
2. O ambiente `release`, criado à mão, restrito às tags `v*` (*Deployment branches and tags*) e com a aprovação de uma pessoa (*Required reviewers*). Sozinho ele não basta, porque um workflow alterado pode não usá-lo: a trava principal é a da tag.

### Passos

1. Ensaie: `make release-check` na sua máquina (requer Docker com buildx, Helm, oras e Python 3.11+) ou o disparo manual do workflow **Versão**, que faz tudo menos publicar.
2. Num pull request, ponha a versão em `version` e `appVersion` do `Chart.yaml` e nas imagens do `values.yaml`, e troque `[Não lançado]` por `[X.Y.Z] - AAAA-MM-DD` no `CHANGELOG.md`, com uma seção `[Não lançado]` vazia acima.
3. Depois do merge, crie a tag no commit da `main`: `git tag -a vX.Y.Z -m vX.Y.Z && git push origin vX.Y.Z`. Se você tem uma chave de assinatura no Git, use `-s` no lugar de `-a`; quem prova a origem do que é publicado é a assinatura do workflow. Para testar antes, use `vX.Y.Z-rc.1` no mesmo commit: a candidata não muda nada no repositório.

O workflow confere a tag, o chart e o changelog, roda os testes (ou [aproveita os que já rodaram](#quando-os-testes-não-se-repetem)), constrói, procura vulnerabilidades e ensaia a publicação num registry descartável. Só então envia as imagens sem tag, assina, põe as tags (a do chart por último) e cria a versão no GitHub. Uma tag publicada nunca é sobrescrita: para corrigir, lance outra versão.

Se falhar no meio, use **Re-run failed jobs**, em até 30 dias: ele reaproveita as imagens já construídas. Não use *Re-run all jobs*: ele constrói de novo, com outros digests, e a publicação recusa o que já tiver tag.

Publicada a versão, ponha-a em `FROM`, no começo de `deploy/k8s/test-upgrade.sh`: é dela que o ensaio da atualização (`make kube-upgrade-check`) passa a partir. Se a API mudou, ajuste também o `before` de `test-upgrade.py`, que roda na versão publicada.

Depois da primeira publicação, confira sem login se os sete pacotes estão públicos: num fork, o GitHub pode criá-los como privados.

### Quando os testes não se repetem

Se o CI completo já aprovou exatamente o commit da tag, na `main` ou num branch `ci/` deste repositório, a versão não o roda de novo. O resumo da execução traz o link da aprovação. O CI que ainda está rodando, falhou em algo ou pulou o teste no cluster não conta, e aí os testes rodam ali mesmo. A varredura das dependências e das imagens, o ensaio da publicação e as assinaturas acontecem sempre. O motivo está na [ADR 0056](../adr/0056-aproveitar-a-aprovacao-do-ci.md).

### Vulnerabilidades

A varredura reprova em gravidade alta ou crítica quando já existe correção. O mesmo agendamento semanal instala o chart num cluster descartável (`make kube-check`) e, em outros, ensaia a atualização da última versão publicada (`make kube-upgrade-check`) e a queda do control plane e do Relay com [reserva](alta-disponibilidade.md) (`make kube-standby-check`), como no pull request que muda algo dele ou as migrações e a cada versão. As dependências (`make deps-check`) são examinadas no pull request que as muda, a cada versão e toda semana. As imagens, a cada versão e toda semana, junto com as da última publicada. O Dependabot propõe atualizações semanais, inclusive das imagens base, fixadas por digest. Ele não alcança duas versões escritas nos Dockerfiles: confira-as antes de lançar.

- `MISE_VERSION`, em `sandbox.Dockerfile`;
- o `pnpm` do `npm install`, em `web.Dockerfile`.

Quando a correção não depende de nós, registre a exceção em [`.trivyignore.yaml`](../../.trivyignore.yaml), com o motivo e uma validade curta. Vencida, ela volta a reprovar.
