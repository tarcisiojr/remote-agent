# Changelog

O que muda para quem instala e usa o Remote Agents. O formato segue o [Keep a Changelog](https://keepachangelog.com/pt-BR/1.1.0/), e as versões, o [SemVer](https://semver.org/lang/pt-BR/): em `0.x`, uma versão menor (`0.1` → `0.2`) pode quebrar compatibilidade. Como lançar, conferir e atualizar: [versões](docs/operations/versoes.md).

## [Não lançado]

## [0.13.0] - 2026-12-26

Dá para ver, editar, commitar e enviar o código pelo navegador, sem instalar nada.

**O editor no navegador vem desligado**, e um administrador o liga em **Configurações → Segurança**. No Kubernetes, foi testado só em clusters descartáveis de um nó.

### Adicionado

- **Editor de código no navegador**: a árvore de arquivos, a busca, a ajuda da linguagem em Go, Java, Python e TypeScript, o commit em nome da pessoa e o envio e a atualização do branch, em outra aba e sem instalar nada. Não tem terminal e não roda o projeto. Roda num ambiente à parte da sandbox, sem o login dos agentes, segredos, variáveis nem o token da conta de código, e só o dono o abre: [como usar](docs/operations/editor-no-navegador.md).
- **O envio pelo editor passa pela plataforma**, com as mesmas regras de branch do agente, só no repositório da sandbox e só com o editor aberto. Uma recusa mostra o motivo na tela, e a auditoria diz que o push saiu do editor e quem o abriu.
- **Regras `sandbox.webEditor`, `sandbox.webEditorSeconds` e `sandbox.webEditorMemoryMb`**, em **Configurações → Segurança**. Vem desligado, com 8 horas de prazo e 2 GB de memória. O time só desliga, encurta ou reduz. Proibir encerra na hora os que estão abertos, e a tela diz antes quantos são.
- **Imagem `web-editor`**, publicada, verificada e assinada com as outras. No Kubernetes, `images.web-editor` já aponta para ela.

### Mudado

- **Abrir no editor** reúne as duas formas, no navegador e na sua máquina, e aparece quando uma delas está ligada.

### Corrigido

- **Duas sandboxes criadas ao mesmo tempo no Docker**, antes do primeiro login da pessoa: às vezes uma delas falhava com `file exists`.
- **Recuperar o disco do registry no Kubernetes** às vezes terminava com o aviso de que ele "ainda guarda o que foi apagado", embora a coleta desse certo: a conferência ouvia o pod antigo, que ainda estava saindo.

### O que muda ao atualizar

- O editor no navegador precisa do [domínio de preview](docs/architecture/08-implantacao.md#preview-das-portas). Sem ele, a regra existe, e a tela diz o que falta.
- Quem copia as imagens para um registry próprio precisa copiar também a `web-editor`, ou deixar `images.web-editor` vazio.
- Quem liga `imageSignatures` com imagens próprias precisa de `images.web-editor` por digest, como as outras, ou vazio.
- A memória do editor conta no painel de uso, no custo e no orçamento do time.

## [0.12.0] - 2026-12-24

A plataforma percebe quando o login do agente muda de conta e pergunta antes de ligar qualquer sandbox. E o revisor de código foi corrigido depois de testado com contas de verdade no GitLab e no GitHub.

**A conferência do login** foi testada com um login de verdade, e a troca de conta, só com um simulado. No Kubernetes, só em testes automáticos.

### Adicionado

- **Aviso quando o login do agente muda de conta.** Antes de ligar uma sandbox, a plataforma confere de que conta é o login que ela vai receber. Se mudou, pergunta se foi você, e nenhuma sandbox sua liga até a resposta. Uma tarefa ou revisão sem ninguém olhando termina na hora, com um aviso. Em **Configurações → Login dos agentes** está a conta de cada um, só pelo id: o token nunca é guardado. Como funciona e o que não impede: [login dos agentes](docs/operations/login-dos-agentes.md).

### O que muda ao atualizar

- **A conferência vem ligada**, também em quem já usa a plataforma. A primeira conta vista é aceita sem perguntar. Um administrador a desliga em **Configurações → Segurança**.

### Corrigido

- **Revisor de código:** quando o servidor não resolve uma conversa que não vale mais, o log do control plane diz o motivo. Antes ela continuava aberta sem explicação. No github.com, um token *fine-grained* não conseguiu resolvê-las: [o que a conta precisa](docs/operations/revisor-de-codigo.md#o-que-aparece-no-mr-ou-pr).
- **Revisor de código:** se o agente não começa em 5 minutos, por falta de login ou parado numa pergunta, a revisão termina com um aviso. Antes ela esperava o prazo inteiro, de 20 minutos: [antes da primeira revisão](docs/operations/revisor-de-codigo.md#antes-da-primeira-revisão).
- **Revisor de código:** o token da conta é conferido antes de abrir a sandbox. Se ele não pode comentar, o gatilho diz o que falta.
- **Revisor de código:** um push avisado antes de o servidor atualizar a mudança não fica mais sem revisão.
- **Claude Code com conta Team ou Enterprise:** cada sandbox nova não para mais para confirmar as configurações que a organização distribui, como o endereço da telemetria. Vale também fora do revisor.
- **Permissões da conta:** um token granular do GitLab aparece como não conferido, e não mais como sem permissão. O mesmo vale para o limite de uso do GitHub.

## [0.11.0] - 2026-12-24

Uma tarefa grande pode ser dividida entre vários agentes, com o resultado reunido num MR ou PR só. Dá para gravar uma sessão e rever depois, e abrir a sandbox no editor da sua máquina. E o Relay também passa a ter uma réplica de reserva.

**Gravar e abrir no editor vêm desligados.** Dividir tarefas vem ligado, e nada começa sem a sua confirmação; para fechá-lo, desligue `split.enabled`.

### Adicionado

- **Reserva também para o Relay**, com a mesma opção `highAvailability.enabled`, que continua desligada de fábrica. Uma segunda réplica assume sozinha quando a primeira cai, trava ou perde a rede, e nunca há duas atendendo. A queda do control plane não tira o Relay do ar, nem o contrário, e a de um nó com os dois custa uma espera só: [quanto leva e o que não cobre](docs/operations/alta-disponibilidade.md).
- Nos ensaios, os terminais ficaram parados de 17 a 23 segundos numa queda do Relay e de 3 a 7 numa parada pedida. Com o nó dos dois ativos perdido, foram até 17 segundos sem interface e 20 sem terminal. O cluster era descartável, de dois nós, e a queda do nó, simulada; ainda não foi testado com um nó de verdade.
- `GET /api/readyz` avisa quando falta a reserva do Relay (`relay_standby`) e quando as sandboxes não têm caminho até o Relay na vez (`relay_route`), com o alerta novo `RemoteAgentsRelaySemRota`. Os alertas `RemoteAgentsSemReserva` e `RemoteAgentsNinguemNaVez` valem também para ele.
- **O terminal avisa quando a última digitação pode não ter chegado**, se a conexão cai antes de o agente responder. Nada é enviado de novo sozinho.
- **Gravar uma sessão e rever depois**, mesmo que a sandbox já tenha sido apagada. Em **Gravar**, no cabeçalho, a pessoa começa; uma faixa diz que está gravando, a ela e a quem acompanha. Em **Configurações → Gravações** ela revê, com velocidade e pulando o tempo parado, baixa em `.cast` ou apaga. Entra o que a tela mostrou, e não as teclas; os valores das variáveis são apagados antes: [como usar, e o que essa limpeza não pega](docs/operations/gravar-sessoes.md).
- **Só quem gravou abre a gravação.** Quem administra vê, em **Retenção de dados**, de quem é, a data e o tamanho.
- **Regras `recording.enabled`, `recording.keepDays`, `recording.sessionMB` e `recording.personMB`**, em **Configurações → Segurança**. Gravar vem desligado, e cada time só restringe.
- `CP_RECORDINGS_MAX_MB` (`recordings.maxMB` no Helm), o espaço de todas as gravações no banco: 10 GB de fábrica.
- **Abrir a sandbox no editor da sua máquina, por SSH**, como o VS Code ou o Zed. O botão **Abrir no editor**, na sessão, traz os comandos para instalar o `ra-editor` e ligar a máquina com um código, mostra quem está conectado e corta o acesso na hora. O acesso é só do dono, vale para uma sandbox e acaba com o login dele. O programa não abre se a configuração do `ssh` da pessoa entregasse algo da máquina dela à sandbox. Testado com o `ssh` do OpenSSH, e ainda não com os editores de verdade: [como usar](docs/operations/editor.md).
- **Regras `sandbox.editor` e `sandbox.editorSeconds`**, em **Configurações → Segurança**: se as pessoas podem usar o editor da própria máquina, e por quanto tempo cada acesso vale. Vem desligada; o prazo é de 8 horas. O time só desliga ou encurta.
- O programa `ra-editor`, para macOS e Linux, na imagem web de cada versão, em `/downloads/`, com as somas SHA-256.
- **Dividir uma tarefa entre agentes.** Em **Tarefas divididas**, você escreve as partes, e cada uma ganha um agente, uma sandbox e um branch. No fim, outro agente junta os branches, resolve os conflitos e abre um MR ou PR só; se preferir, fique com um por parte. A tela mostra o estado de cada parte, quem espera a sua resposta e o gasto: [como usar](docs/operations/tarefas-divididas.md). Testado com servidor e agente simulados, e ainda não com os de verdade.
- **O agente pode propor a divisão, e só você a começa.** Você lê, muda e confirma cada parte.
- **Uma parte que falha não derruba as outras:** refaça só ela, termine você na sandbox dela, siga sem ela ou cancele tudo.
- **Regras `split.enabled`, `split.maxParts` e `split.parallel`**, em **Configurações → Segurança**. Vêm ligadas, com até 4 partes por tarefa e 2 ao mesmo tempo; o time só desliga ou diminui. O perfil Restrito as fecha.

### Alterado

- As sandboxes novas percebem em até 15 segundos um Relay que parou de responder, e voltam em até 5, em vez de 30, depois que há um no ar. As já criadas continuam como estavam.
- Quando muitas sandboxes voltam juntas, o Relay limita quantas consultam o control plane ao mesmo tempo. As outras esperam, sem perder o acesso.

### Corrigido

- **Ao criar uma sessão**, num instante raro o botão que a criou ficava com o foco, e o que se digitava não chegava ao terminal.

### O que muda ao atualizar

- Quem já usa `highAvailability` marca antes o pod do Relay, para ele não sair do ar durante a troca: `kubectl -n ra-control label pod -l app=relay remote-agents.active=true`. São até 4 conexões a mais no Postgres.
- Nada é gravado até a organização permitir. Antes de ligar, confira o espaço em disco do Postgres: as gravações ficam nele, cifradas com uma chave do cofre. Sem cofre, não dá para gravar.
- **O backup não leva as gravações**, para uma apagada não voltar numa restauração.
- **Sandboxes criadas antes da atualização** não abrem no editor: crie outra.
- **Um arquivo de política exportado antes** não traz as regras novas, e aplicá-lo as deixa como estão.

## [0.10.0] - 2026-12-24

Dá para conversar com a sessão pelo Slack ou pelo Google Chat. Cada pessoa pode entrar com a própria conta nos servidores MCP que pedem login. E o provedor de login pode mudar os times na hora, mandando os grupos por SCIM. As três novidades vêm desligadas.

**A conversa pelo chat, o login nos servidores MCP e os grupos por SCIM** foram testados com serviços simulados, e ainda não com os de verdade. Comece por um espaço, um servidor e um time de teste.

### Adicionado

- **Conversar com a sessão pelo Slack ou pelo Google Chat.** Quando um agente precisa de você, abre um fio na sua mensagem direta com o app. Você responde ali, e a resposta do agente volta no fio. Vem desligado: quem administra liga o canal em **Configurações → Chat**, e cada pessoa liga a própria conta em **Configurações → Avisos**, com um código. Um pedido de permissão do agente continua só na sessão, e hoje só o Claude Code recebe mensagens assim. Testado com serviços simulados, e ainda não com os de verdade: [como ligar e o que conferir](docs/operations/conversa-pelo-chat.md).
- **Regra `sharing.chatContent`**, em **Configurações → Times**, com o nome **Deixar conversar pelo chat**: decide se o que se conversa nas sessões pode sair para o chat. Vem desligada, e o time só pode desligá-la.
- **A conta de chat segue as regras dos tokens de API:** a senha redefinida e o SCIM a desligam, e quem entra por um provedor precisa ter entrado no prazo de **Exigir login a cada quantos dias**, mesmo com os tokens desligados.
- **Servidores MCP com o login de cada pessoa (OAuth).** Quem cuida do servidor confere e aprova o endereço de login, cada pessoa escolhe **Conectar**, e os agentes dela usam o servidor em nome dela. O token fica na plataforma, que o renova, avisa quando é preciso autorizar de novo e o revoga ao desfazer: [como usar](docs/operations/servidores-mcp.md#login-de-cada-pessoa).
- **Regra `profiles.mcpLogins`**, em **Configurações → Perfis e skills**, com o nome **Servidores MCP com o login de cada pessoa**. Vem desligada, e cada time só restringe.
- `CP_MCP_CLIENT_METADATA` (`mcpServers.clientMetadata` no Helm), para uma instalação que a internet alcança se apresentar sem cadastro aos servidores de login.
- **O provedor de login pode mandar os grupos por SCIM, e o time muda na hora.** Quem sai do grupo perde o time e o que vinha dele sem esperar o próximo login: convites, sessões e previews de outras pessoas, contas e variáveis do time. Quem foi incluído à mão continua. Em **Configurações → Acesso → Grupos e times**, escolha **Do provedor, por SCIM** e ligue cada grupo recebido a um time: [como usar](docs/operations/contas-pelo-provedor.md#grupos). Testado com um provedor simulado, e ainda não com um de verdade.
- **Um grupo renomeado ou recriado no provedor espera você conferir** antes de pôr alguém no time.
- **Um freio segura o grupo esvaziado por engano.** De fábrica, os grupos de um provedor tiram até 10 pessoas de times por hora; o aviso que passa disso é recusado inteiro, e quem administra é avisado.
- A tela mostra os grupos que o provedor mandou, a que time cada um está ligado e quem está neles e não entra, com o motivo. A do time diz por qual grupo cada pessoa está ali.

### Alterado

- **A tela do SCIM abre rápido com milhares de pessoas**: a conta é feita no banco.

### Corrigido

- **Fechar ou recarregar a página de uma sessão** podia, num instante raro, derrubar a conexão da sandbox com a plataforma e interromper por segundos quem mais a usava.

### O que muda ao atualizar

- **O aviso no espaço do Google Chat passa a levar só o link**, sem o pedido do agente nem o título da sessão. O título que o agente dá à sandbox ou ao MR também não vai, em nenhum aviso. Para voltar ao que era, ligue **Deixar conversar pelo chat**.
- **Sandboxes criadas antes da atualização** mandam ao chat só a primeira linha da resposta do agente. Crie outra para receber o texto inteiro.
- **Se há outro proxy ou Ingress na frente da plataforma**, tire do registro dele tudo o que começa com `/api/auth/mcp/` antes de ligar a regra: a volta do login traz um código na URL.
- **Quem envia a política de perfis pela API** (`PUT /profile-policy`) precisa incluir `mcpLogins`.
- **Restaurar um backup** desfaz as conexões das pessoas aos servidores MCP: cada uma conecta de novo.
- **Nada muda até você escolher o SCIM como origem dos grupos.** Os que vêm do login continuam valendo do mesmo jeito.
- **Restaurar um backup** apaga os grupos recebidos por SCIM e tira dos times quem estava por eles.
- **Para devolver o acesso de administrador direto no banco**, o comando também solta o papel do grupo: [o passo](docs/architecture/04-seguranca.md#papéis-e-times).

## [0.9.0] - 2026-12-23

Quem entra com senha pode ter um segundo fator, e a organização pode exigi-lo. O provedor de login pode desligar uma pessoa na hora, por SCIM. Uma segunda réplica do control plane pode ficar de reserva e assumir sozinha quando a primeira cai.

**O SCIM** foi testado com um provedor simulado, e ainda não com um de verdade. **A troca de réplica** foi ensaiada num cluster descartável de dois nós, e ainda não com a queda de um nó de verdade. As duas opções vêm desligadas.

### Adicionado

- **Segundo fator para quem entra com senha**, com um aplicativo de códigos e códigos de recuperação. Cada pessoa liga o seu em **Configurações → Senha e segundo fator**, e é avisada quando alguém que sabe a senha dela erra o código 5 vezes: [como usar](docs/operations/segundo-fator.md).
- **Regra `login.secondFactor`**, em **Configurações → Segurança**: opcional, obrigatório para quem administra ou para todas as contas com senha. Quem ainda não tem o liga no próximo login. Vem opcional, e o perfil Restrito o exige de todos.
- **Um provedor de login pode ter de provar o segundo fator**, pelos campos `acr` ou `amr` do token. Vale também para o SSO da instalação, por `CP_OIDC_REQUIRE_ACR` e `CP_OIDC_REQUIRE_AMR`.
- **Quem administra zera o segundo fator** de quem perdeu o celular. Para o único administrador, há o comando `second-factor-reset` no servidor.
- **A pessoa é avisada quando quem administra gera uma senha nova para a conta dela.**
- **Reserva do control plane**, com `highAvailability.enabled` no chart. A segunda réplica assume cerca de 16 segundos depois de a primeira cair, travar ou perder a rede, e em 1 a 2 numa parada pedida sem nada no meio. Nunca há duas trabalhando, e o que foi revogado durante a troca continua revogado. As sandboxes continuam, e as telas reconectam: [como ligar e o que não cobre](docs/operations/alta-disponibilidade.md).
- Com a reserva ligada, a interface também roda em duas réplicas.
- `GET /api/readyz` diz o papel da réplica, e há métricas e alertas para quando não há reserva ou ninguém assumiu.
- **O provedor de login pode criar e desligar pessoas por SCIM 2.0.** Quem é desligado lá perde o acesso aqui na hora: logins, tokens de API, convites, terminais e previews abertos, gatilhos e agendamentos. As sandboxes e o resto ficam. Ligue em **Configurações → Acesso**, com um token só para isso: [como usar](docs/operations/contas-pelo-provedor.md). Os grupos continuam vindo do login. Testado com um provedor simulado, e ainda não com um de verdade.
- **Um freio segura desligamentos em massa.** De fábrica, um provedor desliga até 10 pessoas por hora; o resto é recusado, e quem administra é avisado. Desligar uma pessoa não espera.

### Corrigido

- Ir a outro aplicativo ou aba e voltar, no meio do login, não apaga mais o que a pessoa já tinha preenchido.

### O que muda ao atualizar

- **Nada muda no login até alguém ligar o segundo fator.**
- **O perfil Restrito passa a exigir o segundo fator.** Quem já o aplicou continua como está. Para aplicá-lo de novo, ligue antes o seu.
- **Restaurar um backup** também apaga os códigos de recuperação do segundo fator, que cada pessoa gera de novo.
- **A reserva não muda nada até você ligá-la.** Antes de ligar, [marque o pod que está no ar](docs/operations/alta-disponibilidade.md#ligar): sem isso, uma réplica nova que não sobe tira a plataforma do ar. Ela pede Kubernetes 1.30 ou mais novo, dois nós, OpenBao e uma conexão direta com o Postgres, sem PgBouncer. O Docker Compose continua com uma réplica.
- **O Relay continua com uma réplica.** Se o nó dele cai, os terminais ficam fora até o Kubernetes o refazer.
- **Quem o provedor bloqueou só ele libera.** A tela **Pessoas** diz quando é o caso. Quem já estava bloqueada continua, pela administração.
- **Para devolver o acesso de administrador direto no banco**, o comando agora limpa também quem bloqueou: [o passo](docs/architecture/04-seguranca.md#papéis-e-times).

## [0.8.0] - 2026-12-23

O provedor de login pode pôr e tirar pessoas dos times, pelos grupos de lá. O cluster pode recusar imagens sem a assinatura esperada. Quem conduz a sessão de outra pessoa perde o controle se o dono se afasta.

**Os grupos do login** foram testados com um provedor simulado, e ainda não com um de verdade. Comece por um time de teste.

### Adicionado

- **O cluster pode recusar imagens sem a assinatura esperada**, com `imageSignatures.enabled` no chart e o Kyverno 1.20 ou mais novo, que você instala. As da plataforma precisam da assinatura do workflow que as publicou ou da sua chave; as outras conhecidas, do digest; e o resto é recusado. Vem desligado, e `auditOnly` só relata: [como ligar, com espelho interno e sem internet](docs/operations/assinatura-no-cluster.md).
- **O controle de uma sessão acaba se o dono se afasta**, mesmo com a tela aberta. Depois de 5 minutos sem usar a plataforma, quem conduzia volta a só ver, com o motivo na tela. Um minuto antes, a tela do dono pergunta **Você ainda está aí?**, e a resposta não digita nada no terminal: [como funciona](docs/operations/compartilhar-sessao.md#fique-por-perto).
- **Regra `sharing.driveIdleSeconds`**, em **Configurações → Times**, com o nome **Espera pelo dono ausente**: de 3 a 15 minutos, e o time só diminui. O perfil Restrito usa 3.
- **Os grupos do provedor de login podem dar e tirar times**, com o papel de cada um. Quem administra diz, em **Configurações → Acesso**, que campo do token traz os grupos e que grupo entra em que time. Vale a cada login, para o SSO da instalação e para os provedores OpenID Connect. Quem foi incluído à mão continua no time, e um campo que falta não tira ninguém: [como usar](docs/operations/grupos-do-login.md).
- **Um grupo pode dar o papel de administrador**, por uma opção à parte, desligada de fábrica.

### Corrigido

- O terminal aberto não some mais quando a sandbox reconecta ou o Relay demora a responder. A tela trocava para "Sessão encerrada" por alguns segundos e perdia, sem aviso, o que a pessoa digitava.
- O guia de versões copiava as imagens para o registry do cluster sem a assinatura. O `oras cp` agora leva `-r`.
- **Durante uma atualização, dar ou assumir o controle não manda mais criar outra sandbox.** Se o Relay ainda é da versão anterior, a tela diz que a plataforma está sendo atualizada e pede para tentar em alguns minutos. O convite e o controle já dado continuam valendo.
- **Com o login por senha desligado, uma conta com senha não conta mais como o administrador que resta**: ela não entra, e a plataforma podia ficar sem ninguém que a administrasse.

### O que muda ao atualizar

- **Quem já deixa dar o controle passa a ter o prazo de 5 minutos.** Para outro valor, use **Configurações → Times**. Não há como desligá-lo.
- **Quem já aplicou o perfil Restrito** continua com 5 minutos: aplique-o de novo para ter os 3.
- **Nada muda nos times até alguém ligar um grupo a um deles.**
- **Restaurar um backup** desliga os grupos de todos os provedores. As ligações ficam para conferir.

## [0.7.0] - 2026-12-23

As tarefas abertas por issues e agendamentos deixam de receber as variáveis da pessoa sem ela escolher. A conta de código de um time pode ser um GitHub App instalado, com acesso curto e por repositório, no lugar de um token colado.

**O GitHub App do time** foi testado com um servidor simulado, e ainda não com o GitHub de verdade. Experimente primeiro num repositório de teste.

### Adicionado

- **Escolher que variáveis suas as tarefas recebem**, em cada gatilho e agendamento: nenhuma, só as marcadas, ou todas. Só o dono muda e vê os nomes. Se faltar uma, o agente a pede, e você a libera só naquela sandbox, pelo alerta ou em **Variáveis**: [como usar](docs/operations/variaveis.md#nas-tarefas-de-issues-e-agendamentos).
- **Regra `sandbox.taskVariables`**, em **Configurações → Segurança**: a organização ou o time proíbe que as tarefas recebam variáveis da pessoa, mesmo as já escolhidas. Vem permitida, e o perfil Restrito a proíbe.
- **O robô do time pode ser um GitHub App instalado**, no lugar de um token colado. Quem administra cadastra a chave privada do App em **Configurações → Acesso**, e um maintainer escolhe, em **Configurações → Times**, os repositórios que administra no GitHub. Cada operação usa um acesso de cerca de uma hora, de um repositório e só com as permissões dela, que a plataforma renova e que não entra na sandbox. Uma conta com token passa para o App sem recriar sandboxes nem gatilhos. Se a instalação for suspensa ou removida, a conta para e diz por quê, também no sino de quem cuida do time. **Testado só com um GitHub simulado**: [como usar](docs/operations/robo-por-github-app.md).
- No GitLab, a tela de conta do time explica o equivalente, o token de acesso de projeto ou de grupo, que já podia ser colado.

### Segurança

- **Um gatilho ou agendamento novo não entrega mais as suas variáveis ao agente.** Antes iam todas, e o texto de uma issue podia influenciar o que ele fazia com elas. As do time continuam seguindo a regra delas.

### O que muda ao atualizar

- **Os gatilhos e agendamentos que já existem continuam recebendo todas**, para nada parar. **Configurações → Automação** os marca com **Revisar**: escolha só as de que cada um precisa, ou confirme em **Manter todas**.
- **Um agente cuja chave é uma variável sua** precisa que você a inclua em cada gatilho ou agendamento novo. A tela avisa qual é.
- **Quem cria gatilhos com um token de API** só os cria sem variáveis. O dono escolhe depois, no navegador.
- **Quem já aplicou o perfil Restrito** continua como está: aplique-o de novo para ter a regra.
- **Restaurar um backup** deixa todos os gatilhos e agendamentos sem variáveis da pessoa, até o dono escolher de novo. Vale também para um pacote de uma versão anterior.
- O ambiente das tarefas abertas antes de atualizar ainda tem os valores até ser recriado. Para tirá-los já, apague essas sandboxes.
- **Nada muda nas contas de time até alguém cadastrar a chave do App.** Se as pessoas já conectam pelo GitHub App, é o mesmo App.
- **O que um App instalado escreve não aciona nem comanda gatilho nenhum**, em qualquer time, mesmo que ele esteja em **Quem mais pode acionar**.
- **Uma conta de time por App só usa projetos do GitHub ligados ao repositório.** Ao trocar o token pelo App, ligue antes o projeto que um gatilho usa.
- **Depois de restaurar um backup**, as contas de time por App ficam paradas até quem cuida de cada time confirmar a instalação.

## [0.6.0] - 2026-12-23

A organização, os times e as pessoas passam a guardar pedidos prontos, os playbooks, e a ligar os agentes a servidores MCP sem entregar a credencial à sandbox. Quem acompanha uma sessão pode abrir a aplicação que roda nela, se o dono deixar.

**Os servidores MCP e o preview compartilhado** foram testados com serviços simulados. Experimente primeiro com um servidor de teste e, no preview, com o seu domínio e o seu proxy.

### Adicionado

- **Playbooks**, em **Configurações → Perfis e skills**: pedidos prontos, com campos a preencher, da organização, do time ou seus. Ao criar uma sandbox ou sessão, escolha um, preencha e leia o texto final antes de enviar, com qualquer agente que receba uma mensagem ao abrir. Há quatro exemplos para começar, e nenhum é criado sozinho. A organização pode desligar os pessoais: [como usar](docs/operations/playbooks.md).
- **Gatilhos e agendamentos podem seguir um playbook**, preso a uma versão. A nova só vale quando o dono a aceita, vendo a diferença. O que vem de uma issue ou de um alerta entra marcado como texto de terceiros.
- **Abrir a aplicação da sandbox a quem acompanha uma sessão**: em **Compartilhar → Preview**, o dono escolhe a porta e a pessoa a abre no navegador dela, num endereço que só funciona para ela. **Ela age na aplicação como o dono agiria**, com o que a sandbox alcança, e a tela diz isso ao ligar. Fechar corta na hora, inclusive um WebSocket ou um download no meio. Vem desligado: a organização liga a regra `sharing.preview`, em **Configurações → Times**, e o time só a fecha. Os convites que já existem não ganham nada: [como usar](docs/operations/compartilhar-sessao.md#abrir-o-preview).
- **Servidores MCP da organização, do time e de cada pessoa**, em **Configurações → Perfis e skills**: cadastre um servidor remoto por HTTPS, teste, e os agentes das sandboxes o recebem. O pedido sai pela plataforma, que acrescenta a credencial sem entregá-la à sandbox. Dá para liberar só algumas ferramentas. As tarefas que rodam sem ninguém por perto só usam o servidor em que alguém ligou isso, e quem cuida dele é avisado se uma ferramenta mudar. A auditoria diz quem usou qual ferramenta, sem os argumentos. Ainda não servem os que pedem o login de cada pessoa (OAuth), os que rodam por comando e os que dependem de uma sessão contínua. **Testado com um servidor simulado**: [como usar](docs/operations/servidores-mcp.md).
- **Regras dos servidores MCP**: se cada pessoa pode ter os próprios, quantos por perfil, e o tamanho e o tempo de cada pedido. O perfil Restrito desliga os pessoais; quem já tinha desligado as skills pessoais também fica com eles desligados.

### Alterado

- **API:** `PUT /profile-policy` passa a exigir `personalPlaybooks` e `maxPlaybooks`, e `PUT /teams/{id}/profile-policy`, `personalPlaybooks`. As duas rotas só valem pelo navegador.
- **O arquivo de regras e a API das regras dos perfis ganham campos**: `personalMcp`, `maxMcpServers`, `maxMcpKb` e `mcpSeconds`. Um script que grava essas regras pela API precisa mandá-los.
- Depois de restaurar um backup, os servidores MCP voltam desligados e sem credencial: [o que fazer](docs/operations/backup.md).

### Segurança

- **A página de um preview não consegue mais trocar o login de quem a abre.** Com o preview num domínio vizinho ao da interface, um script podia gravar um cookie com o nome do da plataforma. Com HTTPS, os cookies da plataforma agora têm o prefixo `__Host-`, que o navegador só aceita do próprio endereço.
- **A página de um preview não age mais no de outra sandbox.** Os endereços são vizinhos, e o navegador mandava o cookie do dono: um formulário ou WebSocket de um preview usava o outro. As portas da mesma sandbox continuam a se chamar.
- **Um cookie da aplicação fica no endereço dela.** O preview tira o `Domain` do que ela grava, os cookies com nome da plataforma, a ordem de apagar os dados do site e o endereço do preview no `Referer`. Um script ainda grava cookies comuns no domínio pai: use um [domínio só para previews](docs/architecture/08-implantacao.md#preview-das-portas).

### O que muda ao atualizar

- **Todos entram de novo uma vez**, nas instalações com HTTPS, porque o cookie do login mudou de nome. As sandboxes e as tarefas continuam.
- **Um proxy na frente da interface** precisa mandar a ela o domínio de preview inteiro. O endereço de quem recebeu um convite não começa com `sbx-`.
- Uma aplicação que dividia um cookie entre duas portas do preview, com `Domain`, deixa de recebê-lo na outra.

## [0.5.0] - 2026-12-23

As contas do GitHub e do GitLab passam a ser conectadas sem colar token. Quem administra escolhe quanto tempo o login no navegador vale. A fila de tarefas ganha uma tela, e o que espera nela é conferido antes de começar. Os prints do navegador vão para o MR no GitLab, e os blueprints salvos se atualizam sozinhos.

**A conexão sem token, os prints no MR, a correção do CI, o revisor e o quadro do git** foram testados de ponta a ponta com serviços simulados, e ainda não com contas reais do GitHub e do GitLab. Experimente primeiro num repositório de teste.

### Adicionado

- **Atualizar o workspace de um blueprint salvo**: a manutenção abre a sandbox de teste com o workspace salvo, busca o código novo, roda a preparação e os `checks` e, se tudo passar, o salva de novo. Até lá o anterior continua valendo, também se faltar espaço ou a plataforma cair no meio. Arquivos que só existiam nele ficam; um conflito com o repositório ou um commit não enviado, também num submódulo, faz a rodada falhar, com o motivo. A tela mostra antes o espaço que cada atualização usa. Usa a conta e uma vaga de quem ligou, e vem desligado: [como usar](docs/operations/manutencao-dos-blueprints.md#atualizar-o-workspace-salvo).
- **Prazos do login no navegador**, em **Configurações → Segurança**: a organização escolhe a validade, de 1 hora a 30 dias, e o tempo sem uso. Só o que a pessoa faz conta como uso, e não a tela que se atualiza sozinha. A plataforma avisa antes, e dá para entrar de novo por cima da tela, sem perder o que se escrevia. O que roda nas sandboxes continua. Diminuir vale também para quem já entrou. De fábrica, continuam as 12 horas: [como funciona](docs/operations/login.md).
- **Onde você está conectado**, em **Configurações → Logins**: veja os navegadores em que entrou e saia de um ou de todos; sair de todos sai também do SSO da instalação. Quem administra encerra os logins de alguém em **Acesso**. Do dispositivo, a plataforma guarda só o nome do navegador e do sistema.
- **Ver e tirar tarefas da fila**, em **Configurações → Automação → Na fila**: o que espera uma vaga ou a verba do time, por gatilho, há quanto tempo, por quê e até quando, com as revisões e as correções do CI na mesma lista. O dono do gatilho e quem mantém o time tiram uma tarefa ou todas, e a issue recebe uma resposta. Cada gatilho tem um prazo de espera, de 1 a 90 dias: [como funciona](docs/operations/tarefas-em-espera.md).
- **Conectar contas de código sem colar token**: com a aplicação do GitLab ou o GitHub App cadastrado em **Configurações → Acesso**, cada pessoa autoriza na página do servidor. O acesso dura horas, a plataforma o renova, inclusive durante um clone longo, e apagar a conta o revoga lá. Uma conta com token passa para a aplicação sem mudar as sandboxes nem os gatilhos que a usam. Se o servidor recusar o acesso, a conta para, diz por quê e aparece no sino do dono. As contas de time continuam por token. **Testado com servidores simulados, e ainda não com contas reais**: [como usar](docs/operations/conectar-por-oauth.md).
- **Recusar tokens pessoais novos**, em **Configurações → Times**, para a organização toda. Os que já existem continuam valendo, mas não podem ser trocados por outro. Vem desligado.
- **Publicar um print no MR**: em **Mudanças → Prints**, o dono escolhe o MR e vê antes a imagem inteira, a conta que assina e quem poderá vê-la. Num repositório público, é qualquer pessoa. A imagem sai sem metadados, e apagá-la aqui depois não a tira do GitLab. No GitHub ainda não dá, porque ele não documenta uma API para isso: [como usar](docs/operations/navegador.md#publicar-no-mr).
- **O agente pode publicar prints sozinho** nas tarefas de um gatilho, até um limite por MR, só os da própria sessão. Ninguém olha a imagem antes, e por isso vem desligado: precisa da opção no gatilho e da regra nova `sandbox.publishPrints`, que a organização liga em **Configurações → Segurança** e o time só fecha. Quem liga lê quem verá as imagens; se o repositório ficar mais aberto, a opção se desliga e o dono é avisado. Testado com um GitLab simulado: [como usar](docs/operations/navegador.md#deixar-o-agente-publicar).

### Alterado

- **A plataforma confere a issue antes de começar uma tarefa que esperou.** Se ela foi fechada, perdeu a label ou ganhou um MR ou PR enquanto esperava, a tarefa sai da fila com o motivo. Se o texto mudou, o agente recebe o de agora.
- **A vaga alterna entre os gatilhos.** Antes, um gatilho com muitas issues segurava os outros.
- **Somar o gasto de um time grande não atrasa mais os eventos dos outros gatilhos.**
- A lista de prints mostra miniaturas, em vez de baixar cada imagem inteira.
- A imagem do navegador traz os avisos de todos os pacotes, os textos completos das licenças e a lista das versões e dos pacotes-fonte. Refaça-a: [o que conferir ao redistribuir](docs/operations/navegador.md#se-você-redistribui-a-imagem).

### Corrigido

- **Versões automáticas de blueprint não se acumulam mais.** Uma atualização diária deixava uma versão com o log da construção por dia, para sempre. Ficam as 20 mais novas de cada blueprint, as que a tela mostra. As versões que uma pessoa salvou nunca saem.
- **Uma sandbox de um blueprint salvo recebe o código novo mesmo com mudanças locais no workspace.** Bastava um arquivo do git mudado, como um lockfile, para ela ficar no commit antigo, com o aviso de repositório incompleto. Agora as mudanças ficam, e só um conflito no mesmo arquivo a mantém onde estava. Um arquivo ignorado também não é mais sobrescrito.
- **Salvar um blueprint sem espaço no disco** agora é recusado antes de a cópia começar, com o motivo. No Docker, 1 GB fica sempre livre.
- **Uma página ou um navegador que não responde não segura mais os pedidos seguintes do agente.** Cada espera tem prazo, e um navegador preso é fechado para o próximo pedido abrir outro.

### Segurança

- **Um token na configuração do git não vai mais para um blueprint.** Salvar uma sandbox já recusava chaves e arquivos com credenciais, mas não olhava `.git/config`: quem tinha posto um token no endereço de uma remota o entregava a todos que usam o blueprint. Agora ela é recusada, também nos submódulos. Confira os blueprints já salvos de um workspace assim, apague-os e troque o token.

### O que muda ao atualizar

- **O perfil Restrito** passa a limitar o login a 8 horas, e a 30 minutos sem uso. Quem já o aplicou continua como está: aplique-o de novo para ter os prazos.
- **Sair, ou perder o login, fecha também os terminais e previews** abertos naquele navegador. Antes, um preview aberto podia durar mais que o login.
- **Restaurar um backup desconecta todos**, para não reviver um login encerrado depois da cópia.
- **Uma tarefa espera na fila por no máximo 35 dias**, ou pelo prazo do gatilho. As que já esperavam contam desde quando entraram.
- **Uma tarefa que esperava na hora do backup volta à fila**, em vez de falhar, e só começa depois que uma pessoa a confirma.
- Os webhooks ganham o evento `task.canceled`, e o estado de uma tarefa na API, o valor `canceled`.
- **Nada muda nas contas até alguém cadastrar uma aplicação.** Se houver um proxy ou Ingress na frente da interface, tire `/api/auth/connection` do registro dele antes disso: a URL traz um código de uso único.
- **`DELETE /api/v1/connections/{id}` responde 200 com `revocation`**, que diz se o acesso foi revogado no servidor, e não mais 204 sem corpo. A das contas de time não mudou.
- **Parar a plataforma pode levar até 3 minutos**, no Compose e no Kubernetes, para terminar o que está em andamento, como renovar o acesso de uma conta. O normal é parar em segundos.
- **Depois de restaurar um backup**, quem conectou sem token precisa conectar de novo: a renovação guardada na cópia já foi gasta.
- As sandboxes que já existem continuam com o `agentd` antigo, sem os prazos novos do navegador.
- A restauração de um backup desliga, em todos os gatilhos, a publicação de prints pelo agente.

## [0.4.0] - 2026-12-23

O agente corrige sozinho o CI que falhou no MR ou PR dele; variáveis passam a valer por time e por repositório; e quem administra ganha perfis prontos de segurança, auditoria exportável e prazos de guarda. Numa sessão compartilhada, o dono pode mostrar também as mudanças e os anexos.

**A correção do CI, o revisor e o quadro do git** foram testados de ponta a ponta com serviços simulados, e ainda não com contas reais do GitHub e do GitLab. Experimente primeiro num repositório de teste.

### Adicionado

- **Exportar a auditoria** em **Configurações → Auditoria**, em CSV ou JSON Lines, por período, ou pela API com o escopo `audit:export`. Textos digitados, nomes de sessão e segredos não saem, e cada exportação fica registrada: [como usar](docs/operations/auditoria.md).
- **Entregar a auditoria a um SIEM** pelos webhooks da organização, com o evento `audit.recorded`: assinado, com o mesmo `id` do arquivo e com novas tentativas por 72 horas. O webhook mostra o período que faltar no destino, e parar a cópia deixa um registro nela. Vem desligado: [como usar](docs/operations/auditoria.md#entregar-a-um-sistema).
- **Retenção de dados** em **Configurações → Retenção de dados**: por quanto tempo ficam a auditoria, as tarefas e revisões encerradas e os registros de execução. A tela mostra o que um prazo menor apagaria e pede confirmação. Sem ninguém mexer, nada muda. A auditoria tem um mínimo de 180 dias, que só quem opera a instalação altera, em `CP_AUDIT_MIN_DAYS` ou `audit.minDays`: [como funciona](docs/operations/auditoria.md#por-quanto-tempo-guardar).
- **Perfis prontos de segurança e política por arquivo**, em **Configurações → Segurança**. A organização aplica de uma vez o perfil **Padrão**, com as regras de uma instalação nova, ou o **Restrito**, ou guarda as regras num arquivo e as leva a outra instalação. Antes, uma comparação mostra cada regra que muda, com o risco das que ficam mais abertas em destaque, o que acontece com o que já está ligado ou compartilhado e quantos blueprints deixariam de abrir sandboxes. O arquivo não leva segredos, pessoas nem times, e rede, repositórios, tempos e limites ficam de fora. Só quem administra aplica, pelo navegador: [como usar](docs/operations/politicas-de-seguranca.md#perfis-prontos-e-arquivo).
- **Variáveis de ambiente por time e por repositório.** Os maintainers guardam em **Configurações → Times** as que as sandboxes do time recebem, de qualquer membro, sem ninguém ver o valor. As suas e as do time podem valer em um repositório só. Quando o nome se repete, a sua vence a do time, e **Variáveis**, no menu da sandbox, mostra de onde vem cada uma e por quê. As do time nunca chegam a uma sandbox pessoal, ao revisor de código nem ao teste de blueprint, e as sessões novas de quem sai do time abrem sem elas. A organização pode proibi-las em **Configurações → Segurança**: [como usar](docs/operations/variaveis.md).
- **Mostrar as mudanças e os anexos de uma sessão compartilhada**: em **Compartilhar**, o dono escolhe, por pessoa ou para todos de um time convidado, quem também lê os commits e os diffs da sandbox e quem baixa os arquivos enviados na sessão. É só leitura, e desligar interrompe até um download no meio. Todo convite, novo ou antigo, nasce sem as duas. A organização decide o que pode ser oferecido, e o time só restringe: as mudanças vêm ligadas, e **os anexos, desligados**, porque podem ter segredos. As mudanças são da sandbox inteira, também as das outras sessões e as que não foram commitadas: um `.env` fora do `.gitignore` aparece. A auditoria registra quem mostrou, deixou de mostrar e baixou. Nas sandboxes criadas antes, os anexos não podem ser mostrados: [como usar](docs/operations/compartilhar-sessao.md#mostrar-mudanças-e-anexos).
- **Correção do CI**: quando o CI do MR ou PR que uma tarefa abriu falha, o agente recebe a falha com o fim dos logs, corrige e envia outro commit no mesmo branch. Liga-se em cada gatilho, com 1 a 5 tentativas por MR ou PR. A plataforma para e chama uma pessoa se a mesma falha volta, se as tentativas acabam ou se a definição do pipeline muda; uma falha que não é do código não conta. A organização e o time definem os limites em **Configurações → Segurança**. No GitHub, um token fine-grained precisa também da permissão **Actions**, de leitura. Vem desligada, e foi testada com serviços simulados, ainda não com contas reais: [como usar](docs/operations/correcao-do-ci.md).

### Alterado

- **Um branch protegido com um caractere invisível no nome é recusado.** Ele parecia protegido, e a regra não valia para nenhum. O que já estiver gravado assim continua lido: tire-o e escreva o nome de novo.
- **A auditoria marca como afrouxamento** ligar o endereço da sessão no git e deixar cada time mudar a identificação do agente.
- **Uma sessão nova abre com as variáveis de agora**, inclusive sem as que você removeu. Antes, a removida só sumia ao suspender e retomar a sandbox.
- **Uma proposta de blueprint do agente que traga o valor de uma variável salva é recusada**, com o nome dela.

### Corrigido

- O último evento de um gatilho podia ficar em "revisão na fila" depois de a revisão já ter terminado.

### O que muda ao atualizar

- A limpeza dos registros de uso com mais de 400 dias passa a aparecer na auditoria (`retention.purge`) e na métrica da rotina `retention`, e não mais na `usage`.
- Um pedido de rede respondido não é mais apagado em 30 dias: sai da tela nesse prazo e fica guardado pelo da auditoria, que de fábrica é para sempre.
- O agente que recebe uma issue é instruído a continuar do branch dela, se ele já existir no servidor.
- **As sandboxes que já existem não recebem variáveis de time nem de repositório.** A tela delas avisa: crie outra. As suas, que valem em todos os repositórios, continuam chegando.
- **Um backup não leva os valores das variáveis de time e de repositório.** Depois de restaurar, guarde-as de novo.

## [0.3.0] - 2026-12-23

O agente revisa MRs e PRs e testa a aplicação num navegador; o dono de uma sessão pode dar o controle a um colega; e cada time tem limite de sandboxes, orçamento que impede e destinos de rede próprios. Corrige duas falhas de segurança da 0.2.0 na rede interna.

**O revisor e o quadro do git** foram testados de ponta a ponta com serviços simulados, e ainda não com contas reais do GitHub e do GitLab. Experimente primeiro num repositório de teste.

### Adicionado

- **Limite de ligadas por time, e orçamento que impede novas sandboxes**, em **Configurações → Uso**. O limite soma as sandboxes de todas as pessoas no time e não exige um preço. Com a opção de impedir, o time que atinge a verba não cria até o dia 1 ou até a administração aumentar; tarefas esperam na fila, alertas e agendamentos são pulados com o motivo no gatilho. Nada ligado é desligado, e as pessoas ainda retomam as suas. Os dois vêm desligados: [como usar](docs/operations/orcamento.md#impedir-novas-sandboxes).
- **Dar o controle de uma sessão compartilhada**: o dono deixa quem a acompanha digitar no terminal dele, por até 1 hora, e retoma na hora ao digitar. Uma pessoa por vez, só entre quem divide um time e só com o dono na sessão. Quem digita alcança os segredos da sandbox e publica com as contas do dono; os commits e MRs passam a dizer que ela também conduziu, e a auditoria registra quem e quando, nunca o texto. **Vem desligado**: a organização liga em **Configurações → Times**, e o time só restringe. Só vale para sandboxes criadas a partir desta versão: [como usar](docs/operations/compartilhar-sessao.md#dar-o-controle).
- **Navegador da sandbox**: o agente abre a aplicação num navegador sem tela, clica, digita, confere o console e a rede e tira prints, em qualquer agente. Só o dono vê os prints, em **Mudanças → Prints**, por 7 dias ou o prazo que a organização escolher. O navegador sai só pelo proxy, com a rede do blueprint, e não alcança a rede interna. É opcional: quem opera constrói a imagem (`images.browser` no chart, `CP_BROWSER_IMAGE` no Compose), e cada blueprint o liga com `"browser": true`. A organização e o time podem proibi-lo em **Configurações → Segurança**: [como usar](docs/operations/navegador.md).
- **Destinos de rede por time**: em **Configurações → Times**, quem é do time vê os destinos que só as sandboxes dele alcançam e pede outros, como um registry ou o git do time. Quem administra responde na mesma tela dos pedidos por blueprint, com os mesmos prazos. Não vale para as sandboxes pessoais dos membros, a lista de um blueprint continua fechando o que não inclui, e mudar ou sair do time muda o alcance em até 20 segundos, sem reiniciar: [como usar](docs/operations/rede.md#destinos-de-um-time).
- **Pedir o nome completo** de um serviço da empresa que só um curinga libera, em **Destinos recusados**. Quem aprova vê em destaque que o nome leva à rede interna.
- **Revisor de código**: um agente lê cada MR ou PR quando abre, sai de rascunho ou alguém comenta `/agent revisar`, e a plataforma publica um resumo e comentários nas linhas, com a gravidade. Uma revisão nova atualiza a anterior. Ele nunca aprova nem mescla, e a sandbox dele recusa push. Se o repositório exige conversas resolvidas para mesclar, os comentários vão no resumo; ligada depois da primeira revisão, a exigência vale para as conversas já abertas até a revisão seguinte resolvê-las. Um fork só é revisado a pedido de quem administra o repositório, e sem o login do agente, a não ser que a organização permita. Vale para GitLab e GitHub, com qualquer agente homologado. Liga-se em cada gatilho, e a organização e o time definem os limites em **Configurações → Segurança**. Cada revisão usa uma vaga e conta no limite e no orçamento do time do gatilho: sem lugar, ela espera. Testado com serviços simulados, ainda não com contas reais: [como usar](docs/operations/revisor-de-codigo.md).

### Segurança

- **Trocar de blueprint não abre um serviço da rede interna.** Afeta a 0.2.0, só quando um nome completo que leva à rede interna foi liberado a um blueprint, um curinga da organização também o cobre, e o agente troca uma sandbox de outro blueprint para esse. Ela chegava ao serviço sem ninguém ter aprovado. Agora o limite guardado diz quais nomes completos quem administra liberou, e o que só está na lista de um blueprint não conta.
- **Encerrar um nome completo corta também as conexões abertas.** Afeta a 0.2.0, só quando um curinga continua cobrindo um nome da rede interna que deixou de estar liberado por inteiro, para a organização ou para um blueprint. As conexões novas eram recusadas, mas a que já estava aberta seguia até alguém a fechar. Agora ela cai em até 20 segundos. Atualize o proxy de saída.

### O que muda ao atualizar

- **Uma sandbox que o agente trocou de blueprint antes desta versão** deixa de alcançar um serviço da rede interna liberado só ao blueprint dela, se ela guarda um limite: ele não diz quem liberou o nome. Crie uma sandbox nova. O que a organização liberou pelo nome completo continua.

## [0.2.0] - 2026-12-23

Blueprints que se testam, se atualizam e têm a própria rede; imagens verificadas e assinadas; custo e orçamento por time; e trabalho em conjunto numa sessão. Corrige também uma falha de segurança da 0.1.0 no proxy de saída.

**O quadro do GitHub Projects e do GitLab** foi testado de ponta a ponta com serviços simulados, e ainda não com contas reais. Experimente primeiro num quadro de teste.

### Adicionado

- **Testar um blueprint antes de publicar**: com a opção ligada no blueprint, cada versão salva abre uma sandbox de teste, que clona o repositório escolhido, roda a preparação e os comandos de `checks` do `devcontainer.json`. Se algo falhar, a versão atual continua valendo, e quem edita lê a saída. O teste usa a conta de código e uma vaga de quem salvou, só para ler, sem as variáveis nem o login dos agentes, e cede a vaga quando a pessoa precisa dela. Vem desligado: [como usar](docs/operations/manutencao-dos-blueprints.md).
- **Atualizar um blueprint automaticamente**: num blueprint com Dockerfile, a plataforma refaz a imagem no dia e na hora escolhidos e, se a pessoa quiser, quando surge a correção de uma falha de segurança. A versão nova tem os mesmos arquivos e só vale depois de passar no teste. Ela usa a conta e uma vaga de quem ligou, e para até essa pessoa confirmar se outra mudar os arquivos. **Atualizar agora** faz o mesmo na hora. Vem desligado: [como usar](docs/operations/manutencao-dos-blueprints.md#atualizar-automaticamente).
- **Painel de uso** em **Configurações → Uso**: pessoas ativas, sessões, tarefas, tempo das sandboxes ligadas e recursos reservados, em até 90 dias. Cada pessoa vê o próprio uso; o maintainer, o total do time; administrador e auditor, a organização e cada time. Só há totais, nunca de quem é o uso. Sai em CSV e pela API, com o escopo `usage:read`. A medição começa na atualização: [como ler](docs/operations/uso.md).
- **Sugerir numa sessão compartilhada**: o dono pode deixar quem acompanha escrever textos para o agente. Nada chega a ele sem o dono ler e aceitar, e só com o agente parado: um aceite nunca responde a um pedido de permissão. O agente trata o texto aceito como pedido do dono, com as contas dele. Vem ligado para quem convida escolher; a organização e cada time desligam em **Configurações → Times**, e os convites que já existem continuam só para ver. Com o OpenCode, com agentes cadastrados sem base e nas sandboxes criadas antes desta versão, o dono copia e cola: [como usar](docs/operations/compartilhar-sessao.md#sugerir).
- **Custo estimado e orçamento por time** em **Configurações → Uso**: com um preço por vCPU·h e GB·h, o painel e o CSV mostram quanto custa o que as sandboxes reservaram, e o dono vê o custo de cada sandbox no menu dela. A administração dá a cada time uma verba mensal; os maintainers são avisados em 80% e, com a administração, em 100%. Nada é interrompido, e sem um preço nada muda. Não inclui o uso do modelo, disco nem rede: [como usar](docs/operations/orcamento.md).
- **Passar o trabalho adiante**: o dono oferece o branch de uma sandbox e um resumo a outra pessoa, que aceita e continua numa sandbox dela, com as contas dela. A conversa, as variáveis, os logins e o que não foi enviado ao git ficam. A primeira sessão pode começar com o resumo, em qualquer agente que receba uma mensagem ao abrir; nos outros, é só copiar. Vem ligado entre quem divide um time; a organização e cada time desligam em **Configurações → Times**. Só vale para sandboxes criadas a partir desta versão: [como usar](docs/operations/compartilhar-sessao.md#passar-adiante).
- **Segurança das imagens dos blueprints e dos agentes**: cada imagem é usada pelo conteúdo exato, assinada com uma chave da instalação e verificada contra falhas conhecidas, com nova verificação toda semana. O editor mostra as falhas de cada versão e separa as que já vêm da imagem da plataforma. Em **Configurações → Segurança**, a organização escolhe a partir de qual gravidade uma versão é impedida, e o time só aperta; a versão anterior continua valendo. O administrador aceita uma falha por até 90 dias, com motivo: [como usar](docs/operations/seguranca-blueprints.md).
- **`sandboxes.requireDigest`** no chart: o cluster recusa imagens de blueprints e de agentes que não venham por digest. Vem desligado.
- **Rede por blueprint**: no editor, quem cuida de um blueprint escolhe a que destinos da internet as sandboxes dele chegam, entre os da organização. Vale também para as abertas, em até 20 segundos, e corta as conexões que perderam o destino. A API do agente e o git da plataforma continuam. O agente não sai da regra: ao trocar de blueprint, a sandbox guarda o limite que tinha. O dono vê o que foi recusado a cada sandbox e pede o que falta; quem administra aprova em **Configurações → Rede**, só para aquele blueprint, por 7, 30 ou 90 dias ou sem prazo: [como usar](docs/operations/rede.md).
- **Imagens sem uso** em **Configurações → Segurança**: a administração vê quais imagens de versões antigas nenhum blueprint, agente ou sandbox usa, nem as suspensas, e quanto ocupam. Vem desligado. Primeiro só relata; depois do primeiro relatório, dá para deixar a plataforma apagar as que passam 7 dias sem uso: [como funciona](docs/operations/limpeza-de-imagens.md).
- **`registry.compact.enabled`** no chart: a plataforma para o registry do cluster, a pedido ou numa hora do dia, e recupera o disco das imagens apagadas. Vem desligado e dá ao control plane só o número de réplicas do registry.

### Corrigido

- **Imagem em vigor apagada junto com uma antiga**, no Kubernetes. O registry apaga pelo conteúdo: se duas versões de um blueprint, ou duas instalações de um agente, saíssem idênticas, apagar a antiga levava a atual, e as sandboxes novas não abriam. A plataforma agora compara nome e conteúdo, e também poupa a imagem com que cada sandbox nasceu, inclusive as suspensas e as reservas.
- **Uma construção que já não vale não volta a valer.** Se o control plane reinicia no meio da construção de uma imagem, a versão fica como falha; a construção antiga, ao terminar depois, já não muda isso, e a imagem que ela deixou é apagada.
- **Construção de imagem interrompida no Kubernetes** (código 137). O cluster contava o disco do build no limite do pod, de 1 GB, e encerrava a construção que o passasse ao durar cerca de um minuto. Afeta a 0.1.0. Agora ela pode usar os 30 GB previstos.

### Segurança

- **Um destino liberado podia levar à rede interna.** O proxy de saída conferia só o nome: quem controla o DNS de um domínio liberado, inclusive por curinga, o apontava para os metadados da nuvem, o banco ou o cofre. Afeta a 0.1.0, principalmente com Docker; no Kubernetes, a NetworkPolicy do chart já barrava. Agora o endereço é conferido na hora de conectar, e a recusa diz o motivo a quem está na sandbox: [como funciona](docs/operations/rede.md#destinos-na-rede-interna).
- **Uma sandbox conseguia travar a lista de rede.** Um pedido a um destino com um nome gigante impedia o proxy de saída de receber mudanças até reiniciar: um destino fechado pelo administrador continuava aberto. Afeta a 0.1.0. Agora o nome é conferido, e o relato das recusas nunca segura a política.

### O que muda ao atualizar

- **Um servidor interno liberado só por curinga deixa de responder pelo proxy.** Se o seu git está numa faixa privada e o que o libera é `.example.com`, libere o nome exato em **Configurações → Rede** ou declare a faixa em `EGRESS_ALLOWED_CIDRS`. Quem já o liberou pelo nome exato não precisa fazer nada, nem quem usa `egress.allowedCIDRs` no chart, que agora vale também para o proxy: confira só se nenhuma faixa ali é maior que `/8` (IPv4) ou `/48` (IPv6), porque ele não inicia. Um servidor na mesma rede do proxy não é mais alcançado de jeito nenhum.
- **As falhas só avisam.** Numa instalação que já tem pessoas, nenhuma imagem é impedida até a organização escolher; numa nova, as falhas críticas com correção impedem. As imagens que já existem são assinadas na primeira partida.
- **O verificador vem ligado** no Compose e, com o registry do cluster, no chart. Ele baixa uma base de uns 3,3 GB de `ghcr.io`, e o dobro cabe no disco durante a troca: deixe 8 GB livres, ou desligue com `CP_SCAN_IMAGE` ou `images.scanner` vazios. Nada sobre as suas imagens é enviado.
- **Nada muda na rede até alguém restringir um blueprint.** Atualize o proxy de saída junto com o control plane: um proxy antigo não conhece as listas e, enquanto houver uma, deixa de receber destinos novos.
- **O control plane passa a listar os pods das sandboxes** no Kubernetes, para saber de quem é cada conexão. O chart já dá essa permissão; quem mantém o próprio Role precisa acrescentar `list` em `pods`.
- **Fechar um destino para a organização** encerra também o que foi liberado a um blueprint nele, e corta as conexões abertas.
- **Não ligue `sandboxes.requireDigest` com sandboxes antigas:** as criadas antes desta versão deixariam de retomar.

## [0.1.0] - 2026-12-22

A primeira versão. A plataforma funciona no ambiente local e no Kubernetes, mas ainda não está pronta para produção: veja [o que falta](docs/architecture/09-roadmap.md#situação-atual).

### Adicionado

- **Sandboxes** sob demanda no Docker e no Kubernetes: criar, suspender, retomar e apagar, com o workspace preservado, suspensão por ociosidade e limite por pessoa.
- **Recuperação de sandbox removida por fora**: se o container ou o StatefulSet sumiu, a interface diz o que houve, e **Retomar** refaz o ambiente sobre os volumes, com o código e as conversas. O que foi instalado fora do workspace se perde. Na dúvida sobre o volume ser o original, só uma pessoa a retoma, nunca um gatilho: [como funciona](docs/operations/backup.md#recuperar-uma-sandbox-removida-por-fora).
- **Sessões** do agente no navegador: terminal completo, anexos, status com prévia, busca e paleta "Ir para", linha do tempo do agente e diff dos arquivos. As conversas voltam depois de suspender a sandbox. Dá para encerrar uma sessão pela barra lateral, sem abri-la, ou pelo botão **Encerrar** do terminal. O título da sessão fica legível em qualquer largura: no celular e em telas médias, as ações que não cabem vão para o menu **…**. O que se digita enquanto o terminal conecta chega ao agente quando ele abre; numa reconexão, ou se a espera passar de 5 segundos, nada é enviado, e a tela avisa.
- **Agentes**: Claude Code e OpenCode em imagens próprias, e cadastro de outros pelo administrador. Eles têm memória entre tarefas e ferramentas da plataforma para relatar progresso, perguntar e pedir segredos. Dois agentes podem ter o mesmo comando, como o de produção e a cópia de homologação: cada um roda a própria instalação e, se tiver uma pasta de estado, guarda o próprio login; sem ela, a cópia usa o do original. Sandboxes criadas antes desta versão não separam os dois: nelas, a sessão, o gatilho e a tarefa agendada são recusados, com um aviso para criar uma sandbox nova. Blueprints feitos sobre uma imagem base antiga precisam de uma versão nova. **Quem já tem dois agentes com a mesma variável da pasta de estado** (`stateEnv`) passa a ter uma pasta por agente: é preciso entrar de novo, e cada um precisa do seu comando de login ([o que fazer](docs/operations/versoes.md#agentes-com-a-mesma-pasta-de-estado)).
- **Duplicar** nas listas de Configurações: agentes, gatilhos, tarefas agendadas, webhooks, blueprints, skills, notas, times, tokens, contas de código e provedores de login. A cópia abre no formulário, sem os segredos, e só é gravada quando a pessoa salva; a do blueprint é feita na hora e abre no editor. O que age sozinho nasce pausado ou desligado; o gatilho, que não tem pausa, pede uma confirmação. Na API, `POST /webhooks` aceita `state: "paused"`.
- **Blueprints** em `devcontainer.json` e Dockerfile, salvos a partir de uma sandbox ou propostos pelo agente, com imagens construídas também no Kubernetes.
- **GitLab e GitHub**: clone, push e abertura de MR ou PR em rascunho com a conta da pessoa, sem o token entrar na sandbox. Cada pessoa conecta quantas contas usar, e a plataforma escolhe a do repositório; as que já estavam conectadas são importadas sozinhas. **Faça um backup antes de atualizar** uma instalação que já tem contas: a importação apaga o token do formato antigo, e uma versão anterior não lê o novo ([contas de código](docs/operations/versoes.md#contas-de-código)).
- **Texto do agente no GitLab é só texto**: uma linha como `/ready` ou `/approve` na descrição de um MR do agente ou num comentário publicado pela plataforma aparece escrita, em vez de ser executada como ação rápida com a conta da pessoa. O MR continua em rascunho até alguém o tirar de lá no GitLab.
- **Repositórios liberados**: a organização, cada time e cada conta de código dizem em quais repositórios os agentes trabalham, todos ou só os escolhidos. Tirar um da lista vale na hora, sem apagar o trabalho, e a tela mostra antes o que é afetado. Na da organização e na do time, entram também as dependências que o git da sandbox lê pela plataforma, no mesmo servidor. Nova sandbox, gatilho e agendamento sugerem os repositórios das contas da pessoa. O que já existe continua em "todos"; na API, `POST /connections` passa a exigir `repositories`: [como usar](docs/operations/repositorios.md).
- **Contas de código do time**: um usuário de robô que os membros usam nas sandboxes do time sem ver o token, com a lista de repositórios própria. Nascem desligadas; o administrador as liga em **Configurações → Times**, e o maintainer cadastra. A conta pessoal continua na frente, sair do time corta o acesso na hora, e o que sai com o robô diz a pedido de quem foi: [como usar](docs/operations/contas-de-time.md). **Faça um backup antes de atualizar**: uma versão anterior não lê contas de time.
- **Gatilhos e agendamentos com a conta do time**: num cadastro novo do time, quem age é o robô; o que já existia não muda de conta. O robô nunca comanda o agente: comandam os usuários das contas pessoais do dono e quem ele liberou. O MR, os comentários e os commits dizem a pedido de quem foi e quem autorizou. Se o dono sai do time, ou se a conta deixa de valer, o gatilho para, mostra o motivo e avisa o dono, sem passar para a conta pessoal: [como funciona](docs/operations/contas-de-time.md#gatilhos-e-agendamentos). Um agendamento cuja conta foi apagada passa a pedir outra, também quando ela era pessoal.
- **Um token de API não usa a conta do time**: a sandbox do time criada por ele fica com a conta pessoal de quem o criou ou, sem uma no servidor, sem conta, como se o time não tivesse robô. Antes, o robô podia entrar sozinho. Quem usa isso em scripts precisa conectar uma conta pessoal. As sandboxes que já existem não mudam. Um token também não altera o gatilho nem o agendamento que age com essa conta: só o apaga e, no agendamento, pausa e executa como está.
- **Políticas de segurança** em **Configurações → Segurança**: a organização decide em quais branches os agentes não publicam, quando recusar as opções de `git push -o` e se há Docker e preview. Cada time só fecha mais, e a tela mostra de quem é cada regra. Numa instalação nova, ninguém publica direto no branch padrão a partir de uma sandbox; **quem já usa não muda** até ligar a regra. O que fica mais aberto pede confirmação e vai marcado para a auditoria. Com um branch protegido, o token da conta precisa ler o projeto pela API: [como usar](docs/operations/politicas-de-seguranca.md).
- **Automação**: gatilhos por issue, comentário e alertas (Grafana, Datadog e qualquer webhook), tarefas agendadas e sandboxes de reserva por gatilho.
- **Trabalhar pelo quadro** do GitHub Projects e do GitLab: pôr o cartão na fila aciona o agente, e a plataforma o move conforme ele trabalha, pergunta, abre o MR ou PR e termina. As pessoas respondem pelos comentários; arrastar de volta retoma, e concluir à mão encerra. Ligue em **Configurações → Automação**, no gatilho, onde também aparece o motivo de um cartão parado. Só comanda quem já aciona o gatilho; obedecer a todos que movem cartões é uma opção que a organização precisa permitir: [como usar](docs/operations/trabalhar-pelo-quadro.md).
- **Docker por sandbox**, isolado na microVM, e preview no navegador das portas que o agente sobe.
- **Login** por OIDC, e-mail e senha, Google e outros provedores, com os papéis `admin`, `auditor` e `dev`.
- **Times**: sandboxes, automações, blueprints e notas podem ser vistos por um time, com maintainers e membros. O terminal é só do dono, inclusive para o administrador.
- **Compartilhar uma sessão**: o dono convida pessoas ou o time para ver uma sessão ao vivo, sem digitar, por um prazo. Ele vê quem está olhando e encerra na hora; sair do time, bloquear a pessoa ou suspender a sandbox também encerra. O que aparece na tela é visto, inclusive segredos, e a tela avisa. Vem ligado só entre quem divide um time; a organização e cada time mudam isso em **Configurações → Times**. Um administrador só vê a sessão se o dono o convidar pelo nome; o convite ao time não o alcança. Auditores não podem ser convidados. Só vale para sandboxes criadas a partir desta versão: [como usar](docs/operations/compartilhar-sessao.md).
- **Avisos** quando o agente precisa da pessoa, também pelo Google Chat.
- **Marca própria**: o R de prompt, feito da haste, do `>` e do `_` do terminal, no ícone da aba, no login e na barra lateral. O `>` acompanha a cor do tema da organização.
- **Administração** na interface: tempos, limites, destinos de rede liberados, temas da empresa e auditoria.
- **Economia de recursos** em **Configurações → Tempos e limites**: apagar as sandboxes suspensas que ninguém retoma, com aviso e data; limitar quantas cada pessoa deixa ligadas ao mesmo tempo; oferecer tamanhos de CPU e memória; e ver o efeito antes de salvar. Um time pode encurtar os prazos. A plataforma não suspende um agente no meio de um comando silencioso nem apaga uma sandbox esquecida com trabalho não enviado, e a pessoa pode fixar a sandbox ou mantê-la ligada por algumas horas. **Ao atualizar, nada disso liga sozinho**, com uma exceção: a sandbox de uma tarefa concluída que ainda tem trabalho não enviado agora ganha um aviso de 7 dias antes de ser apagada. Isso vale também para as que já estavam suspensas ao atualizar, porque não se sabe se tudo nelas foi enviado, e para as que pararam antes de a tarefa ser concluída. Ao retomar, a sandbox passa a usar os recursos atuais do blueprint, e não os de quando foi criada. No `PUT /api/v1/limits`, o campo que o pedido não traz fica como está.
- **Backup** do banco e dos segredos num pacote cifrado, com verificação e restauração para o Docker Compose e o Kubernetes: [como usar](docs/operations/backup.md).
- **Tokens de API** pessoais, com escopos e validade, para scripts e CI. O administrador os liga em **Configurações → Acesso**: [como usar](docs/development/api-tokens.md). A API está descrita em OpenAPI 3.1, em [`docs/api/openapi.json`](docs/api/openapi.json) e em `GET /api/v1/openapi.json`.
- **Webhooks**: eventos de tarefas, sandboxes, sessões e merge requests enviados a um programa seu, assinados no formato Standard Webhooks, com novas tentativas, histórico e exemplos em Go, Node, Python e shell. Nascem desligados; o administrador os liga em **Configurações → Webhooks**: [como usar](docs/development/webhooks.md).
- **Perfis e skills** da organização, do time e de cada pessoa, entregues a todo agente nas sandboxes, com histórico, prévia do que ele vai receber e importação. O perfil pessoal só a própria pessoa lê. Skills com scripts ou comandos automáticos nascem recusadas: [como usar](docs/operations/perfis-e-skills.md). Sandboxes criadas antes desta versão recebem as instruções, mas não as skills.
- **Acesso das sandboxes de vida curta**: cada sandbox usa um token de 1 hora, que ela renova sozinha, no lugar de um de 30 dias. O prazo é ajustável em **Configurações → Tempos e limites**, e o time pode encurtá-lo. A `AGENT_KEY` pode ser trocada sem recriar sandboxes nem recusar webhooks: [como fazer](docs/operations/chave-dos-agentes.md). Trocada sem a anterior, os segredos antigos dos webhooks são recusados, e o log e a auditoria avisam. A sandbox que não consegue guardar a credencial nova avisa o dono, porque uma cópia dela não seria percebida. As sandboxes que já existem continuam com o token antigo; quando ele vencer, retomar [recria o ambiente](docs/operations/versoes.md#acesso-das-sandboxes).
- **Identificação do agente no git**: commits, MRs, PRs e comentários dizem qual agente os fez e se foi com a pessoa ou sozinho; nesse caso, também o que o acionou e quem autorizou. O autor continua sendo o dono da sandbox. A auditoria de cada push passa a trazer branches, commits e a origem da sandbox (a pessoa ou uma tarefa), além da sessão e do modo que ela informa. A organização liga e desliga cada parte, o link da sessão e uma label para os MRs, em **Configurações → Times**, e diz se cada time pode mudar: [como funciona e até onde confiar](docs/operations/autoria-no-git.md). **Ao atualizar, o texto muda sozinho**: os commits das próximas sessões ganham linhas no fim, e os MRs e comentários do agente, um rodapé. Quem não quer desliga cada parte. Um comentário da pessoa que cita o do agente agora chega a ele; antes era ignorado.
- **Observabilidade**: métricas do Prometheus numa porta à parte, desligada por padrão e fora do alcance das sandboxes; `GET /api/readyz`; registros em JSON com o número do pedido; regras de alerta e painel do Grafana: [como ligar](docs/operations/observabilidade.md).
- **Proteção do banco na troca de versão**: o control plane não inicia num banco migrado por uma versão mais nova, ou por uma migração com outro conteúdo, e não muda nada nele: [o que fazer](docs/operations/versoes.md#quando-o-control-plane-recusa-o-banco).
- **Instalação** por um chart Helm, com imagens para `linux/amd64` e `linux/arm64` publicadas por digest, assinadas e com SBOM e proveniência. As imagens dos agentes não são publicadas: cada instalação constrói as suas.

### Segurança

- Saída de rede só pelo proxy, com lista de domínios liberados, e sandbox sem DNS no Kubernetes.
- TLS entre sandboxes, Relay e control plane, com um token de vida curta por sandbox. Apagar, suspender ou bloquear a pessoa corta o acesso na hora, e o uso de uma credencial copiada suspende a sandbox e vai para a auditoria.
- Segredos no OpenBao, com token renovado sozinho.
- Texto de terceiros em issues e alertas chega ao agente como dado, não como ordem.
- Dependências e imagens examinadas a cada versão e toda semana.

### Corrigido

- Uma sandbox com mais de 30 dias deixava de conectar para sempre, no Docker e no Kubernetes. Agora ela continua conectada, e as que já tinham parado voltam ao retomar.

[Não lançado]: https://github.com/tarcisiojr/remote-agents/compare/v0.13.0...main
[0.13.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/tarcisiojr/remote-agents/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/tarcisiojr/remote-agents/releases/tag/v0.1.0
