# Conectar contas de código sem colar token

Com a aplicação do GitLab ou do GitHub cadastrada, cada pessoa clica em **Conectar no GitLab** ou **Conectar no GitHub**, autoriza na página do servidor e volta conectada. A plataforma guarda um acesso que dura pouco e o renova sozinha. Sem aplicação cadastrada, tudo segue por token pessoal.

A conta é a mesma dos dois jeitos: sandboxes, gatilhos, quadros e o revisor funcionam igual. As [contas de time](contas-de-time.md) continuam por token ou, no GitHub, usam o [App instalado](robo-por-github-app.md).

> **Ainda não provado com contas reais.** Foi testado de ponta a ponta com um GitLab e um GitHub simulados, que gastam cada renovação uma vez só. Experimente primeiro com uma pessoa e um repositório de teste.

## Cadastrar a aplicação

Quem administra faz isso uma vez por servidor, em **Configurações → Acesso → Aplicações dos servidores de código**. A tela mostra o **Retorno**, o endereço para onde o servidor devolve a pessoa: `CP_PUBLIC_URL` mais `/api/auth/connection`. Confira se ele é o endereço que as pessoas abrem.

### GitLab

1. No GitLab, crie a aplicação. Para um grupo, em **Settings → Applications** dele; para a instância inteira, em **Admin → Applications**.
2. Em **Redirect URI**, cole o **Retorno**. Deixe **Confidential** ligado.
3. Marque os escopos `api` e `write_repository`, e mais nenhum.
4. Na plataforma, escolha **Cadastrar aplicação** e informe o **Application ID** e o **Secret**. O campo do endereço mostra o servidor que esta instalação usa; se for outro, informe-o. Ele não muda depois.

| Escopo | Para quê | O token pessoal pede? |
|---|---|---|
| `api` | Abrir MRs, comentar, ler issues e mover cartões | Sim |
| `write_repository` | Clonar e enviar branches por HTTPS | Não: no token pessoal, `api` já cobre o git |

O `api` do GitLab alcança tudo o que a pessoa alcança. O que limita os agentes são as [listas de repositórios](repositorios.md).

### GitHub

É um **GitHub App**, e não um OAuth App: o acesso dele vence e só alcança os repositórios em que foi instalado.

1. No GitHub, crie o App na organização, em **Settings → Developer settings → GitHub Apps**.
2. Em **Callback URL**, cole o **Retorno**.
3. Deixe **Expire user authorization tokens** ligado. A plataforma recusa um App cujo acesso não vence.
4. Desligue o **Webhook** do App: os [gatilhos](../development/ambiente-local.md#github) usam o do repositório.
5. Dê só estas permissões:

   | Permissão | Nível | Para quê |
   |---|---|---|
   | Repository → **Contents** | Leitura e escrita | Clonar e enviar branches |
   | Repository → **Pull requests** | Leitura e escrita | Abrir PRs, ler a mudança e comentar nela |
   | Repository → **Issues** | Leitura e escrita | Ler a issue, comentar e pôr labels |
   | Repository → **Workflows** | Escrita | Enviar mudanças em `.github/workflows`. Sem ela, só esses pushes são recusados |
   | Repository → **Actions** | Leitura | [Corrigir o CI que falhou](correcao-do-ci.md). Só se usar a correção |
   | Organization → **Projects** | Leitura e escrita | [Mover cartões](trabalhar-pelo-quadro.md). Só se usar o quadro |

   São as mesmas do token *fine-grained*. O GitHub ainda acrescenta **Metadata**, de leitura.
6. Gere um **Client secret** e cadastre-o na plataforma com o **Client ID**. O App ID não é usado. A chave privada só é precisa para os times usarem o [App instalado como robô](robo-por-github-app.md).
7. Em **Nome do App no endereço**, informe o fim do endereço público dele. Com isso, a tela mostra às pessoas onde instalá-lo. Com a chave privada, o nome vem do GitHub.
8. **Instale o App** na organização e escolha os repositórios.

**Autorizar não é instalar.** O agente só alcança um repositório a que a pessoa tem acesso **e** em que o App está instalado. Se faltar o segundo, clonar responde que o repositório não existe. Em **Permissões**, na conta, a plataforma diz quais repositórios das automações estão fora da instalação e qual permissão falta em cada organização. Quem administra a organização no GitHub os inclui.

O quadro de um projeto de **conta pessoal** não funciona com um App: a permissão Projects é só da organização. Para ele, use o [token clássico](trabalhar-pelo-quadro.md).

### Num servidor próprio

O control plane precisa alcançar o endereço, como já precisa para o token. Os pedidos com o segredo não seguem redirecionamento: informe o endereço final, em `https`.

A volta traz na URL um código que vale uma vez e por poucos minutos, e só serve com um segredo que não sai da plataforma. O nginx da interface não a registra. Se houver **outro proxy ou Ingress na frente**, tire do registro dele o caminho `/api/auth/connection`.

## Conectar

Em **Configurações → Contas de código**, a pessoa escolhe o servidor e conecta. A autorização vale por 10 minutos, na mesma sessão do navegador. Se ela voltar em outra sessão ou para outra pessoa, é recusada.

**Para trocar um token por autorização**, edite a conta e use **Autorizar no GitLab** ou **Autorizar no GitHub**. A conta continua a mesma, com as sandboxes, os gatilhos e as listas. Se a pessoa autorizar com outro usuário, a tela pergunta antes de mudar.

Depois de trocar, revogue o token antigo no servidor: a plataforma não consegue.

## Quando a conta pede para conectar de novo

A conta fica parada, com o motivo, e aparece no **sino** do dono, que leva a ela, até ser conectada de novo ou apagada. Com um webhook de aviso configurado, ele recebe também uma mensagem. As sandboxes e os gatilhos que a usam mostram o mesmo motivo e voltam assim que ele conectar. Acontece quando:

| Motivo | O que houve |
|---|---|
| O servidor não renovou o acesso | A pessoa revogou a aplicação nele, ou a conta ficou parada além do prazo: no GitHub, 6 meses |
| A aplicação foi apagada | Quem administra a tirou da plataforma |
| A plataforma voltou de um backup | A renovação guardada na cópia [já tinha sido gasta](backup.md) |

Um servidor fora do ar não para a conta: a plataforma segue com o acesso atual enquanto ele vale e tenta de novo a cada uso. Se o servidor recusar o acesso antes da hora, ela tenta renová-lo ali mesmo: quem revogou a aplicação lá vê a conta parar no primeiro uso, e não horas depois. Um comando do git em andamento pode falhar nesse momento; repita-o. O segredo da aplicação recusado também não para a conta: corrija-o em **Acesso**, e as contas voltam sem ninguém reconectar.

A renovação vale uma vez só. Parar ou atualizar a plataforma espera as renovações em andamento, em até 3 minutos: não encurte esse prazo no Docker nem no Kubernetes. Se o control plane cair no instante entre receber a nova e gravá-la no cofre, ela se perde, e a conta pede para conectar de novo.

## Apagar

**Apagar uma conta** revoga o acesso no servidor. Se ele não confirmar, ou se a conta estava parada, ela sai da plataforma do mesmo jeito, e a tela avisa para conferir e revogar lá. Se outra conta usa a mesma autorização, ela continua.

**Apagar a aplicação** para as contas conectadas por ela até cada dono conectar de novo, e o aviso aparece no sino de cada um. O acesso já dado só acaba quando vence, porque sem o segredo não dá para revogá-lo. Para cortar na hora, apague também a aplicação no servidor de código. As contas de time pelo App instalado param também.

**Trocar o segredo** não para ninguém. O servidor e o id não mudam, porque os acessos são daquela aplicação: para outra, apague e cadastre de novo.

**Bloquear uma pessoa** para o uso e a renovação da conta, mas não a revoga: o bloqueio pode ser desfeito. Para cortar também no servidor, revogue lá.

## Exigir a aplicação

Em **Configurações → Times → Organização**, desligue **As pessoas podem conectar contas de código com token pessoal**. Vem ligado. Desligado:

- ninguém conecta uma conta pessoal nova com token, em nenhum servidor, mesmo sem aplicação cadastrada: cadastre a de cada um antes;
- **os tokens que já existem continuam valendo**, para não parar o trabalho de ninguém. Não podem ser trocados por outro token: quando vencerem, só pela aplicação;
- as contas de time não mudam: continuam por token ou pelo App instalado.

A opção é só da organização. A mudança vai para a auditoria.

## O que aparece no servidor

O autor do commit, do MR e dos comentários é a pessoa, e a [identificação do agente](autoria-no-git.md) não muda. O GitHub pode mostrar o ícone do App ao lado do que ele publica em nome da pessoa.

## Na auditoria

Procure `connection.create`, `connection.update` e `connection.delete`, que dizem quando foi pela aplicação, e `code_app.create`, `code_app.update` e `code_app.delete`. Nenhuma traz token, código nem segredo.

As decisões estão na [ADR 0044](../adr/0044-conectar-contas-por-oauth.md).
