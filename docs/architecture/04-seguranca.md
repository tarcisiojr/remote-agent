# 04 — Segurança

A plataforma roda na rede interna e executa agentes que leem conteúdo não confiável (issues, READMEs, dependências) e executam comandos. O maior risco **não é um ataque de fora**: é o próprio agente, manipulado por prompt injection, vazar código ou credenciais, ou circular pela rede da empresa.

## Ativos

- Código-fonte da empresa.
- Credenciais (git, APIs de LLM, secrets de projeto).
- Rede corporativa e serviços internos.
- Integridade dos branches protegidos e do que vai para produção.
- Dados de auditoria.

## Ameaças principais

| # | Ameaça | Exemplo |
|---|---|---|
| T1 | Prompt injection leva à exfiltração | Issue manda o agente enviar `.env` para um site externo |
| T2 | Movimento lateral | Agente acessa serviços internos a partir da sandbox |
| T3 | Roubo de credenciais | Token de longa duração lido do ambiente e reutilizado |
| T4 | Mudança não revisada em produção | Agente faz push ou merge em branch protegido |
| T5 | Fuga da sandbox | Exploração de kernel a partir de um container comum |
| T6 | Webhook forjado | Evento falso dispara tarefa com prompt malicioso |
| T7 | Abuso de acesso | Usuário acessa sessão ou workspace de outro |
| T8 | Supply chain | Dependência maliciosa executada durante o build |
| T9 | Tema ou asset malicioso | CSS injection, SVG com script |
| T10 | Webhook de saída como porta para dentro | Endereço que leva o control plane a um serviço interno |

## Controles

### Isolamento (T2, T5)

- Sandboxes num **cluster e VLAN dedicados**, sem rota para a rede corporativa.
- **Isolamento de VM**: Kata Containers (Linux), KubeVirt (Windows), VMs completas (macOS). Nunca container comum compartilhando kernel com o host.
- Um usuário por sandbox; sandboxes efêmeras, workspaces persistidos só em PVC.
- NetworkPolicy default-deny (Cilium). Saídas permitidas: Relay e Egress Proxy.
- Bloqueio de `169.254.169.254`.

- **Configuração do agente por sandbox**: hooks, plugins, servidores MCP e histórico ficam num volume de cada sandbox. Só o login é compartilhado, em outro volume, para a pessoa entrar uma vez. Assim, o que um agente grava na própria configuração não roda em outra sandbox.
- **Sem DNS na sandbox** (Kubernetes): os nomes do Relay e do proxy vão gravados no pod, e só o proxy resolve os domínios liberados.
- **Destino conferido no TLS**: o proxy compara o nome pedido no TLS com o domínio liberado. Sem isso, um domínio liberado numa CDN serviria para chegar a qualquer outro site dela.
- **Registros só de leitura**: entram na allowlist os registros cujo endereço não aceita envio (Maven Central, crates.io, NuGet, Packagist). Armazenamento genérico, como `storage.googleapis.com`, fica de fora: aceita envio para qualquer conta. Os módulos Go, que dependem dele, passam pelo espelho do próprio proxy (`GOPROXY=http://egress:3128/go`), que só aceita GET e só segue para o depósito do Go.
- **Disco limitado** (Kubernetes): cada volume é um disco do tamanho pedido, então encher o próprio não tira espaço do nó nem das outras sandboxes. Depende da StorageClass: as que usam uma pasta do nó (`local-path`, do k3s) ignoram o tamanho.
- **Docker na sandbox**: roda na microVM dela, e partimos do princípio de que o agente é root ali ([ADR 0008](../adr/0008-docker-dentro-da-microvm.md)). `deploy/vm/test-isolation.py` tenta, como root na microVM, chegar ao host, à API do cluster, a outra sandbox, aos serviços da plataforma e à internet sem o proxy, inclusive forjando endereços.

> **Ainda em aberto:** o **login** do agente é o mesmo em todas as sandboxes da pessoa, então uma sandbox comprometida pode usá-lo até ele ser revogado, ou trocá-lo pelo de outra conta. Antes de ligar cada sandbox, a plataforma confere de que conta ele é e, se mudou, pergunta à pessoa ([ADR 0067](../adr/0067-conta-do-login-dos-agentes.md), [guia](../operations/login-dos-agentes.md)). Isso não pega um token de outra conta com o id de antes, nem uma troca que chega às sandboxes já ligadas, nem o login de um agente cadastrado que a plataforma não sabe ler. Importa porque, no Claude Code, a organização de uma conta Team ou Enterprise distribui configurações, inclusive hooks, que a próxima sandbox da pessoa aplica sem perguntar. Também em aberto: domínios liberados que aceitam envio (GitHub, npm, Docker Hub) servem para vazar dados.

### Sem shell interativo para o usuário

A sandbox é operada **pelo agente**, não por um terminal livre:

- Cada sessão é o próprio agente (ex.: `claude`) como programa da sessão tmux. Ao sair do agente, a sessão termina; não existe um shell por trás.
- A plataforma só lista e abre sessões criadas por ela e que ainda mostram o agente. Uma sessão feita direto no tmux, ou com o agente trocado por um shell, não aparece. É uma barreira na interface, não isolamento: o próprio agente executa comandos na sandbox, e quem contém o que ele faz são o container, a rede e os segredos de curta duração.
- O tmux roda sem prefixo e sem atalhos: não dá para abrir janelas novas, desanexar ou entrar em modos que executem comandos.
- O control plane cria as sessões com o agente definido no blueprint; o navegador não escolhe o comando (pedidos com `command` são recusados). Todo blueprint precisa declarar o agente (`sessionInit`).
- **A exceção é o editor da pessoa**, desligado de fábrica: com a regra `sandbox.editor`, o dono abre um shell na própria sandbox por SSH, para o editor da máquina dele. Os limites da sandbox são os mesmos. Nada nela escuta, o acesso vale horas e acaba com o login, e o programa da pessoa não abre se a configuração do `ssh` dela entregasse algo à sandbox ([ADR 0065](../adr/0065-editor-na-maquina-da-pessoa.md), [como usar](../operations/editor.md)).
- **O editor no navegador não abre um shell**, e também vem desligado (`sandbox.webEditor`). Ele roda num ambiente à parte, que recebe o workspace e nenhum login, segredo, variável ou token da conta de código, com o isolamento, a rede e o proxy da sandbox. O código do projeto executa ali, pelos servidores de linguagem e pelos hooks do git: a falta do terminal evita confusão, e quem contém é o ambiente. Nada escuta para fora, o token dele no Relay só serve para alcançar o editor e para o git do repositório da sandbox, com as regras de branch dela e enquanto ele estiver aberto, e só o dono o abre, num endereço próprio que confere cada pedido e cai na hora ([ADR 0068](../adr/0068-editor-no-navegador.md), [como usar](../operations/editor-no-navegador.md)).
- O agente continua executando comandos na sandbox (é o trabalho dele), sob as permissões do modo configurado, e a sandbox continua isolada e com egress restrito.

**O que isso não cobre.** O agente executa comandos, e o Claude Code deixa o usuário fazer o mesmo com o prefixo `!`. Na versão 2.1.352 não há configuração para desligar o `!`, e testamos que um hook gerenciado de `UserPromptSubmit` não o intercepta. Filtrar as teclas no Relay seria fácil de burlar, então não fazemos isso. O controle real são os limites da sandbox, iguais para o usuário e para o agente: sem root, sem rota para a rede interna e com saída só pela allowlist.

**Políticas da empresa para o Claude Code.** `/etc/claude-code` pertence ao root. Um `managed-settings.json` colocado ali pela imagem do blueprint não pode ser criado, trocado ou apagado de dentro da sandbox. O `CLAUDE.md` da mesma pasta é gravado pelo `agentd` e pode ser editado pelo usuário: use-o para orientar, não para impor.

### Egress (T1, T8)

- Todo tráfego externo passa pelo **Egress Proxy**, que só abre os destinos da organização. Um blueprint pode ter uma lista própria, que só reduz: a sandbox alcança o que está nas duas, mais a API do agente ([ADR 0029](../adr/0029-rede-por-blueprint.md), [como usar](../operations/rede.md)).
- O proxy descobre de que sandbox é a conexão pelo IP de origem, que o control plane confere com o Docker ou o Kubernetes. Nada que a sandbox diga sobre si é lido. Sem saber de quem é, recusa.
- **Um nome liberado não leva para dentro.** O proxy confere o IP no momento da conexão, depois do DNS. A própria máquina, link-local, os metadados das nuvens e as redes em que ele está nunca abrem. As faixas privadas só abrem para um destino que quem administra liberou pelo nome exato, ou numa faixa declarada na instalação (`EGRESS_ALLOWED_CIDRS`), e o IPv4 embutido em IPv6 segue a mesma regra ([ADR 0032](../adr/0032-endereco-dos-destinos-liberados.md)). No Kubernetes, a NetworkPolicy (`egress.blockedCIDRs`) continua sendo outra barreira. **Limite:** no Docker, quem controla o DNS de um nome exato liberado ainda o aponta para uma faixa privada fora das redes do proxy.
- **O agente não amplia a própria rede.** Uma sandbox que troca de blueprint guarda o limite que tinha. Um destino fora da organização só é liberado a um blueprint ou a um time por quem administra, a pedido de uma pessoa, com prazo.
- **O destino de um time é das sandboxes dele**, não das pessoas: a sandbox pessoal de um membro não o alcança, e a que sai do time o perde em até 20 segundos, com as conexões abertas ([ADR 0037](../adr/0037-rede-por-time.md)).
- **O navegador do agente não é um atalho.** Só alcança a própria sandbox e, pelo proxy, o que o blueprint libera. Uma página de fora aberta pelo agente não alcança o `localhost`; a que a aplicação abre por link ou redirecionamento, sim, e lê o que o serviço permitir a outros sites. Não resolve nomes, roda sem capability e sem as variáveis da pessoa, e é conduzido por um pipe, sem porta. O isolamento interno do Chromium fica desligado, porque a sandbox recusa namespaces: uma página que o explorasse teria o que o agente já tem ([ADR 0036](../adr/0036-navegador-da-sandbox.md)).
- **Um print só sai da plataforma por decisão de alguém.** O dono o publica depois de vê-lo inteiro e de ler quem o verá. O agente só publica sozinho com o gatilho e a regra `sandbox.publishPrints` ligados, os da própria sessão, no MR da tarefa e até um limite. Quem liga lê quem verá as imagens; se o projeto ficar mais aberto, a opção se desliga. Apagar o print ou fechar a regra impede até o que está a caminho. A imagem sai sem metadados. **Limite:** nenhum filtro acha um segredo numa imagem, e o que foi publicado fica no servidor de código ([ADR 0047](../adr/0047-print-no-mr.md)).
- Dependências vêm do mirror interno (Nexus/Artifactory), que pode aplicar política de pacotes.
- Log de todas as conexões de saída, enviado ao SIEM.

### Credenciais (T3)

- **Tokens de curta duração**: com a aplicação do servidor cadastrada, a pessoa conecta por OAuth do GitLab ou GitHub App, e o acesso vence em horas ([ADR 0044](../adr/0044-conectar-contas-por-oauth.md), [como usar](../operations/conectar-por-oauth.md)). Sem ela, vale um token pessoal, que a organização pode recusar.
  - A volta do servidor só vale uma vez, por 10 minutos, na sessão e para a pessoa que começou, com PKCE e endereço de retorno fixo. O código e o `state` não vão para registro nenhum da plataforma.
  - Cada renovação vale uma vez: a plataforma faz uma por conta de cada vez e grava antes de a anterior ser esquecida. Só a recusa do servidor para a conta, e o dono é avisado.
  - O acesso fica preso ao servidor, ao usuário e à aplicação para os quais foi emitido, e os pedidos com o segredo da aplicação não seguem redirecionamento.
  - Apagar a conta revoga o acesso no servidor, e a tela diz se ele não confirmou. Bloquear a pessoa impede o uso, mas não revoga.
- **A credencial não entra na sandbox**, seja qual for. O git passa pelo Relay, que identifica a sandbox, e o control plane acrescenta a credencial só no clone, fetch e push do repositório dela. Outros repositórios do mesmo servidor são lidos sem credencial, se as listas da organização e do time os liberam, e cada push vai para a auditoria. MR e PR são abertos por uma ferramenta da plataforma, sempre como rascunho.
- **Contas de código**: cada pessoa conecta quantas usar, até 20 ([ADR 0012](../adr/0012-varias-contas-de-codigo.md)). O cofre guarda os tokens e o segredo de cada aplicação, e nenhuma rota os devolve; o banco, o nome, o servidor e o usuário.
  - A sandbox, o gatilho e o agendamento ficam presos à conta com que nasceram ou, se não havia uma, à do primeiro uso. Se ela for apagada, param até o dono escolher outra: a plataforma nunca troca a identidade do agente sozinha.
  - Só o dono vê e escolhe a conta, e conectar, mudar, apagar ou trocar vai para a auditoria (`connection.*`, `sandbox.connection`, `trigger.connection`), sem o token.
  - O token guardado nunca vai a outro endereço: mudar o do servidor exige informar o token de novo. Se o novo for de outro usuário ou servidor, é preciso confirmar.
  - O alcance de uma conta ("Preferida em") só ajuda a escolher. O que limita o agente são as permissões do token e as listas de repositórios: crie um token por servidor, com o mínimo.
- **Contas de time** ([ADR 0022](../adr/0022-contas-de-codigo-do-time.md), [como usar](../operations/contas-de-time.md)): um robô que os membros usam sem ver o token. É uma ampliação de acesso, e nasce desligada.
  - O administrador permite, o maintainer cadastra e escreve a lista, e o membro usa, só em sandbox, gatilho ou agendamento do time. O administrador que não é membro não usa. Um token de API não vê, não cadastra nem escolhe essas contas, e a sandbox, o gatilho ou o agendamento criado por ele usa a conta pessoal ou, sem uma no servidor, nenhuma. Ele também não altera o gatilho nem o agendamento que age com uma, nem o quadro dele: trocar o repositório ou as instruções seria usá-la. Pode apagá-los e, no agendamento, pausar e executar o que já está configurado.
  - Associação, política e listas são conferidas a cada uso da credencial: sair do time corta o próximo git e o próximo MR, com a sandbox ligada. O que já foi clonado fica.
  - Numa sandbox, a conta pessoal vence, e a do time nunca entra no lugar de uma pessoal recusada. Num gatilho ou agendamento novo do time, a do time vem antes; o que já existia não muda.
  - **O robô age, mas nunca comanda.** Num gatilho com ele, o agente obedece aos usuários das contas pessoais do dono e a quem ele liberou. O que o robô escreve não aciona nada, nem se alguém o puser na lista. Num gatilho do time com a conta de uma pessoa, vale o mesmo. Sem ninguém que possa comandar, o gatilho não é criado ou para.
  - **Com um GitHub App instalado** ([ADR 0052](../adr/0052-robo-por-github-app.md), [como usar](../operations/robo-por-github-app.md)), cada operação usa um token de cerca de uma hora, de um repositório e só com as permissões dela. Ele fica na memória do control plane.
    - O App alcança todos os repositórios da instalação. Por isso, quem cadastra prova, com a própria conta do GitHub, que administra cada repositório que põe na lista. A prova vale para o número do repositório no GitHub: outro no mesmo endereço pede outra.
    - **O que o token não limita por repositório:** a permissão de Projects é da organização. A plataforma só usa os projetos ligados ao repositório e recusa os outros, mas esse limite é dela, e não do GitHub. Quem não usa o quadro não deve dar essa permissão ao App.
    - A chave do App vai para o cofre depois de conferida, e nenhuma rota a devolve. Ela vale por todas as instalações do App: use um privado, só da organização.
    - O que o App escreve não comanda o agente em time nenhum. A instalação suspensa ou removida para a conta, e a restaurada de um backup espera uma confirmação.
  - Se a conta do time deixa de valer, o gatilho, o agendamento e as reservas param, com aviso ao dono. Nada passa para a conta pessoal.
  - O membro não descobre o que o robô alcança fora da lista: a busca dele só pergunta ao servidor pelo que está nela.
  - O MR diz a pedido de quem foi feito e, numa tarefa, também quem a autorizou, e os commits levam as linhas do agente, sem opção de desligar. Cada push e MR vai para a auditoria com a conta e o time. O push que abre MR por opção do git é recusado.
  - **O que a lista não limita**: o que o token faz dentro do repositório. Dê ao robô o papel mínimo de escrita.
- **Repositórios liberados** ([ADR 0017](../adr/0017-repositorios-permitidos.md), [como usar](../operations/repositorios.md)): a organização, o time e o dono da conta dizem, cada um, em quais repositórios os agentes trabalham, e valem as três listas juntas. O padrão é "todos"; "só estes" com a lista vazia recusa tudo.
  - Uma função só decide, e a credencial só sai do cofre depois dela: criar, mover e editar, cada clone, fetch e push pela plataforma, abrir MR, comentar, receber evento e executar agendamento passam por ali.
  - Retirar um repositório vale no próximo uso, sem apagar nada.
  - A lista da organização e a do time são do administrador; a da conta, só do dono dela. Mudar vai para a auditoria: com as entradas na organização e no time, só com quantidades na conta, que é pessoal. Um token de API não lê a busca nem muda listas.
  - O git da sandbox passa pela plataforma quando ela tem um repositório e o dono tem uma conta no servidor dele. Por ali, outro repositório do mesmo servidor só é lido, sem credencial, se a organização e o time o liberam. Uma dependência pública precisa estar nessas listas; a da conta não entra, porque ela não é usada.
  - Quem salva uma lista manda a que viu: se outra pessoa a mudou no meio, a resposta é 409, e nada reabre por engano.
  - **O que a lista não faz**: não alcança o git que vai direto (sandbox sem repositório, dono sem conta naquele servidor ou outro servidor) nem o uso de uma credencial que alguém pôs nas variáveis dela; isso depende dos destinos de rede liberados. Também não recolhe os blueprints já salvos, que não guardam de qual repositório vieram.
- As chamadas às APIs do GitLab e do GitHub não seguem redirecionamento para outro endereço.
- **Limite**: com o servidor git liberado no egress, um agente malicioso ainda pode enviar dados para lá com uma credencial que não é da pessoa. Onde o git é só o da empresa, tire-o de `egress.allow`: clone e push do repositório da sandbox continuam pela plataforma.
- **Credential Injector** no Egress Proxy: o proxy adiciona o token às requisições para hosts permitidos, então o segredo não entra na sandbox. 🔬 Validar com git sobre HTTPS e com cada client.
- Secrets que precisam estar no ambiente (ex.: variáveis de teste) vêm do OpenBao com TTL e escopo, e são auditados.
- Uma [variável de time](../operations/variaveis.md) só chega a sandboxes do time, de quem é membro, e nunca ao ambiente do container, que é fixado na criação: o `agentd` a busca a cada partida e antes de abrir cada sessão ([ADR 0039](../adr/0039-variaveis-por-time-e-repositorio.md)). Os nomes que mudam como os programas rodam são recusados no time. **Limite:** o que um processo aberto já leu não se recolhe.
- **As tarefas de gatilhos e agendamentos não recebem as variáveis da pessoa por padrão**, porque quem escreve a issue influencia o agente. O dono escolhe quais vão, só ele vê os nomes, e a regra `sandbox.taskVariables` fecha para todos. A sandbox guarda a escolha, e fechar no gatilho alcança as que ele já abriu, nas sessões novas ([ADR 0049](../adr/0049-variaveis-da-pessoa-nas-tarefas.md)). **Limite:** o container de uma tarefa anterior a isso tem os valores no ambiente até ser recriado.
- Quando falta uma, o agente a pede com `request_secret`: só o nome e o motivo passam pela conversa. A pessoa salva o valor na plataforma, que o entrega às sandboxes ligadas dela num arquivo `0600`, sem passar pelo modelo nem pelos logs do Relay e do agentd. O agente consegue ler o valor dentro da sandbox, como qualquer variável dela: não salve ali o que o agente não deve usar.

### Integridade do código (T4)

- A plataforma abre MR e PR sempre em rascunho e não oferece ao agente uma ferramenta de merge.
- **O push direto no branch padrão é recusado pela plataforma**, e em outros que a organização ou o time escolher ([guia](../operations/politicas-de-seguranca.md), [ADR 0023](../adr/0023-politicas-de-seguranca.md)). Numa instalação que já existia, a regra vem desligada: ligue-a em **Configurações → Segurança**.
- **Proteja o branch padrão também no GitHub ou no GitLab**, exigindo revisão: a regra da plataforma não alcança quem publica por fora dela. Dê à conta o menor papel que permita criar branches.
- **O que o agente fez é identificado** ([guia](../operations/autoria-no-git.md), [ADR 0019](../adr/0019-autoria-do-agente-no-git.md)), com o modo: assistido, na sessão que a pessoa abriu, ou autônomo, com o que o acionou e quem autorizou.
  - **Garantido:** a sandbox, o dono, o repositório e a tarefa que abriu a sandbox. Estão em todo `git.push` da auditoria, com os branches e commits pedidos, e, se ele saiu do editor no navegador, qual e quem o abriu; e na auditoria de MRs e comentários.
  - **Informado pela sandbox:** a sessão, o modo que vem dela e as linhas do commit. O agente é dono do ambiente e pode mudá-los.
  - O registro do push é da tentativa: o servidor de código ainda pode recusá-la.
  - O rodapé é escrito pelo servidor, que filtra do texto do agente o que o esconderia ou imitaria. É um filtro, não uma garantia.
  - **Opções do push** (`git push -o`): com `merge_request.*`, o GitLab abriria um MR por fora da plataforma, até com merge automático. Numa sandbox de tarefa, com a conta do time ou onde há branch protegido, só passa `ci.skip`, comparada letra por letra, e qualquer outra faz o push ser recusado. A organização pode mudar o caso das tarefas. Nos demais todas passam, e a auditoria guarda os nomes.
  - Fechar, mover e mudar labels não têm texto: o modo vai só na auditoria.

### Imagens dos blueprints e dos agentes (T4)

Detalhes no [ADR 0026](../adr/0026-verificacao-e-assinatura-das-imagens.md) e no [guia](../operations/seguranca-blueprints.md).

- **O conteúdo é o que foi construído.** A sandbox usa a imagem pelo digest, e a assinatura da instalação, conferida antes de criá-la, o liga ao blueprint, à versão e aos arquivos de que ela saiu. Trocar a etiqueta no registry ou a linha no banco faz a sandbox ser recusada.
- **O cluster pode conferir por conta própria**, com o Kyverno: as imagens da plataforma pela assinatura, as outras conhecidas pelo digest, e o resto é recusado, mesmo para quem cria um pod sem passar pelo control plane. Vem desligado ([guia](../operations/assinatura-no-cluster.md), [ADR 0054](../adr/0054-assinatura-conferida-no-cluster.md)).
- **Falhas conhecidas impedem a versão nova**, conforme a regra da organização, que o time só aperta. O que vem da imagem da plataforma aparece separado. Uma exceção tem motivo, autor e prazo.
- **"Não verificada" nunca aparece como "sem falhas"**, e a organização pode impedir também essas.
- **O verificador trata a imagem como hostil:** roda sem rede (no Kubernetes, só com o registry do cluster), sem credencial, com memória e tempo limitados, e monta a imagem só para leitura. Quem baixa a base de falhas é outro contêiner, que não vê imagem nenhuma e sai por uma porta do proxy que as sandboxes não alcançam.
- **A limpeza não apaga o que alguém usa.** Ela nasce desligada, relata antes de apagar e confere o uso, por nome e por conteúdo, antes de cada imagem ([ADR 0031](../adr/0031-limpeza-das-imagens.md)). Para recuperar o disco do registry, o control plane só ganha a leitura e a troca do número de réplicas desse Deployment, com `registry.compact.enabled`.
- **Limite:** o verificador acredita no que a imagem declara. Ele encontra descuido, não um Dockerfile feito para enganá-lo; a barreira para esse é o isolamento da sandbox.

### Entradas externas (T6)

- Webhooks com assinatura verificada (`X-Gitlab-Token`, `X-Hub-Signature-256`). O segredo é obrigatório e gerado pela plataforma; só o dono do gatilho o consulta, e a consulta vai para a auditoria.
- **Gatilhos de ferramentas** (Grafana, Datadog e outras): aciona quem tem o token do gatilho. O conteúdo do evento entra no prompt como dado, entre marcas, e não como instrução; o mesmo evento não abre outra tarefa em 24 horas, e cada gatilho abre até 10 por hora.
- **Tarefas sem ninguém por perto**: no modo Autônomo, a plataforma dispensa o aviso do próprio Claude Code e a aprovação dos servidores MCP do repositório. Quem criou o gatilho escolheu esse modo, e o limite continua sendo a sandbox: isolamento, rede por allowlist e MR em rascunho.
- **Issues**: o agente comenta, fecha e muda labels só na issue que abriu a sandbox, com a conta do gatilho, até 30 ações por tarefa.
- Regras de gatilho com **lista de quem pode disparar** (usuários, grupos, labels).
- **Repositório aberto**: só o dono do gatilho e as contas que ele liberou acionam o agente; a conta de robô do time, nunca. Issue, label ou comentário de outra conta é ignorado, em qualquer modo, e o gatilho registra o motivo. Quando alguém liberado aciona o agente numa issue escrita por outra pessoa, o texto dela vai separado e marcado como informação, não ordem. Essa marcação reduz o risco, mas não é uma barreira: leia a issue de um estranho antes de pôr a label, e não dê ao gatilho variáveis valiosas.
- **Quadro do git** ([ADR 0018](../adr/0018-trabalhar-pelo-quadro.md)): mover o cartão comanda o agente e segue a mesma lista de quem aciona. Obedecer a todos que movem cartões exige a permissão da organização (`policy.boardMovers`, desligada), que o time só pode recusar (`policy.noBoardMovers`), e a escolha do dono no gatilho; a regra é conferida ao salvar e a cada movimento. Se o servidor não diz quem moveu, vale o autor da issue, que não aparece como quem pediu. A conta de robô do time nunca comanda pelo quadro, nem com essa permissão. Só o dono lê os quadros e liga o acompanhamento, que usam a conta do gatilho; se ela é a do time, ele também precisa de uma conta pessoal no servidor, e mudá-lo vai para a auditoria (`trigger.flow`).
- **Revisor de MRs e PRs** ([ADR 0035](../adr/0035-revisor-de-codigo.md)): o que ele lê é de terceiros, então a sandbox dele recusa push, só tem na rede os destinos do agente e só recebe duas ferramentas, ler a mudança e entregar a revisão. Quem comenta é a plataforma, depois de conferir o formato, e o texto sai sem ações rápidas nem menções. As variáveis da pessoa não vão, só as chaves que o agente declara. Num fork, nem elas nem o login, e só quem administra o repositório dispara. **O login do agente fica na sandbox quando a mudança não é de um fork**, na mesma pasta das outras: um agente enganado poderia lê-lo e levá-lo para fora no próprio comentário, que a plataforma publica. Ela recusa as chaves que entregou, como são ou em base64, e esconde os formatos conhecidos, o que atrapalha mas não impede.
- **Correção do CI** ([ADR 0040](../adr/0040-correcao-do-ci.md)): o log é de terceiros. A plataforma o lê na API com a conta do gatilho, segue o redirecionamento sem a credencial e só para endereços permitidos, tira o que controla o terminal e o que parece credencial, corta e entrega por uma ferramenta, entre marcas sorteadas a cada leitura. As tentativas são contadas no banco antes da entrega. Se a definição do pipeline muda entre a falha e o fim da correção, e não é a do branch de destino, a plataforma para, mesmo com o CI verde. **O agente ainda pode afrouxar um teste no código**, e nenhum filtro acha toda credencial: a revisão de uma pessoa e um CI que não imprime segredos continuam necessários.
- Conteúdo de issues e comentários tratado como não confiável: a tarefa roda com o mesmo isolamento e egress restrito.
- **Avisos no Google Chat**: o webhook de cada pessoa fica no cofre e não volta para a interface. A plataforma só aceita `https://chat.googleapis.com/v1/spaces/.../messages`, não segue redirecionamentos e não repete a URL nos erros. O aviso leva o link da sessão e, só com a regra `sharing.chatContent`, o pedido do agente e o título da sessão; nunca a saída do terminal. O texto do agente vai sem formatação de link, para que ele não ponha no chat um link falso com cara de "Abrir a sessão".
- **Conversa pelo chat** ([ADR 0060](../adr/0060-conversa-pelo-chat.md), [como usar](../operations/conversa-pelo-chat.md)), desligada de fábrica:
  - **Quem fala com a plataforma:** todo pedido traz a assinatura HMAC do Slack, com até 5 minutos, ou o token do Google, com emissor, público e prazo conferidos. O corpo tem limite, e uma entrega repetida é descartada. O token do Google não assina o corpo: no caminho, quem protege o texto é o TLS. Ele prova que foi o Google Chat a chamar este endereço, e não de que app veio;
  - **Quem é a pessoa:** um código de uso único, gerado aqui e mandado por ela, nunca o e-mail que o chat informa. Cada mensagem confere de novo o acesso, o segundo fator exigido, o login recente de quem usa um provedor e o dono da sessão. Só mensagem direta, e só as próprias sessões. A pessoa é avisada quando uma conta é ligada, e a senha redefinida ou o corte pelo SCIM desfazem as ligações, como os tokens de API;
  - **O que chega ao agente** é uma linha, sem caracteres de controle, digitada só com ele pronto. Um pedido de permissão aberto nunca é respondido pelo chat: a sandbox confere no instante de digitar;
  - **O que sai** passa pela mesma retirada de credenciais dos logs do CI, vai citado e sem menções nem links disfarçados. Com `sharing.chatContent` desligada, sai só o aviso, sem o título que o agente deu à sandbox ou ao MR, também nos avisos por webhook;
  - **Para onde sai:** endereços fixos de cada serviço. O endereço de resposta que vem num pedido não é usado, e os identificadores são conferidos antes de entrar numa URL;
  - **Uma conversa não cala as outras.** Quando o serviço pede para esperar, só aquela conversa descansa, por até 5 minutos. Cada pessoa recebe até 10 avisos por minuto, e uma sandbox que não responde só atrasa a dona;
  - **O que resta:** quem toma a conta de chat de alguém conversa com os agentes dela até a ligação ser desfeita, e o que saiu fica guardado no serviço de chat.

### Identidade e acesso (T7)

- SSO corporativo (OIDC) com MFA/WebAuthn.
- O administrador acrescenta, em **Configurações → Acesso**, o login próprio (e-mail e senha), o Google e outros provedores OpenID Connect:
  - senhas com Argon2id, de 12 caracteres ou mais, trocadas no primeiro acesso, com até 10 tentativas a cada 15 minutos por conta. As do login próprio podem ter segundo fator (abaixo);
  - no Google, a lista de domínios e e-mails é obrigatória, e o domínio vale pela organização da conta (`hd`), não pelo texto do e-mail. Nos demais provedores, a lista só aceita e-mail verificado;
  - contas de provedores diferentes nunca se juntam, mesmo com o mesmo e-mail;
  - os grupos de um provedor podem dar e tirar times a cada login ([ADR 0053](../adr/0053-grupos-do-login-ligados-a-times.md), [como usar](../operations/grupos-do-login.md)). Um grupo só vale no provedor em que foi ligado, e um campo ausente ou ilegível não tira ninguém. **Limite:** quem perde o grupo continua no time até o próximo login, a menos que os grupos venham por SCIM, e a plataforma confia que a pessoa não edita o campo no provedor;
  - ou os grupos vêm do provedor por SCIM, e valem na hora ([ADR 0063](../adr/0063-grupos-por-scim.md), [como usar](../operations/contas-pelo-provedor.md#grupos)). Só uma das duas origens vale. A ligação é a um grupo escolhido, e não ao nome: um recriado ou renomeado não dá nada até alguém conferir. O grupo só rebaixa o administrador que ele promoveu, nunca o último, e um freio recusa o aviso que tiraria gente demais dos times. **Limite:** quem tem o token do SCIM escolhe quem está nos grupos ligados, também no dos administradores, se houver um;
  - um provedor pode criar e desligar pessoas por SCIM ([ADR 0059](../adr/0059-contas-pelo-provedor.md), [como usar](../operations/contas-pelo-provedor.md)). O token dele só serve ao SCIM, e só o hash fica no banco. Ele só alcança contas do próprio provedor, achadas pelo identificador que o login traz, nunca pelo e-mail; não dá papel a não ser pelo grupo que alguém escolheu para isso, não desliga o último administrador e tem um freio de desligamentos por hora. **Limite:** quem tem o token pode bloquear, dentro do freio, as pessoas daquele provedor, e religar quem ele desligou. A conta da mesma pessoa em outro login continua ativa, e a tela a mostra;
  - bloquear uma pessoa encerra as sessões dela na hora e para os gatilhos de que ela é dona.
- **O login no navegador tem prazo** ([ADR 0045](../adr/0045-login-no-navegador.md), [como usar](../operations/login.md)): 12 horas de fábrica, e a organização escolhe a validade e o tempo sem uso. Só o que a pessoa faz conta como uso. Quando ele acaba, o terminal, os previews e as sessões compartilhadas abertos com ele caem.
- **Segundo fator no login com senha** ([ADR 0057](../adr/0057-segundo-fator.md), [como usar](../operations/segundo-fator.md)): códigos por tempo, opcionais de fábrica, que a organização pode exigir de quem administra ou de todos.
  - A senha certa sem o código não cria login. Fica um login à espera, preso ao navegador, curto, de uso único e com 5 tentativas, que só abre as rotas que o terminam.
  - Uma conta aceita 10 códigos errados por hora e 30 por dia, contados só depois da senha certa. No 5º da hora, a pessoa é avisada.
  - Um código aceito não vale de novo, nem em dois pedidos ao mesmo tempo. A chave fica no cofre, e os códigos de recuperação só como hash.
  - Quando a regra passa a exigir, os logins e os tokens de API de quem não tem fator param, também os de quem tinha um e o desligou. Senha nova, troca de senha e restauração de backup não o tiram. A pessoa é avisada quando quem administra zera o fator ou gera uma senha para ela.
  - De um provedor, a plataforma pode exigir a prova no ID token (`acr` ou `amr`).
  - **Limites:** ele não protege de uma página falsa que repasse o código na hora, e, no primeiro login depois da exigência, quem o liga prova só a senha.
- **Cada pessoa vê onde está conectada e sai de lá**, e a administração encerra os logins de alguém sem ver quais eram. Do dispositivo fica só o nome do navegador e do sistema. Quem sai de todos sai também do SSO, no navegador em que está. **Limite:** encerrar um login à distância não encerra a sessão no provedor.
- Papéis da organização e dos times, decididos num lugar só: ver [Papéis e times](#papéis-e-times).
- Acesso via ZTNA / reverse proxy autenticado, não por VPN aberta.
- `agentd` conecta ao Relay por TLS e confia só na CA informada pelo control plane (`AGENTD_RELAY_CA`). O Relay reconhece cada sandbox pelo token dela: ver [Acesso das sandboxes](#acesso-das-sandboxes). Não há certificado de cliente por sandbox (mTLS); fica para depois, se a empresa exigir.
- As ferramentas da plataforma usadas pelo agente passam pelo Relay, cuja única saída é o control plane. O agente só propõe blueprints: textos com caracteres invisíveis são recusados e o dono da sandbox aprova vendo as instruções completas.
- Fora do provider Docker, o control plane se recusa a iniciar sem `wss://` e `https://` para o Relay. O ambiente local usa HTTP numa rede interna do Docker.
- O Relay só liga uma conexão de UI a uma sandbox se o usuário tiver permissão naquela sessão.

### Acesso das sandboxes

Cada sandbox tem um token de vida curta, assinado e amarrado a ela, e uma credencial que só serve para pedir o próximo ([ADR 0020](../adr/0020-acesso-do-agentd.md), [como operar](../operations/chave-dos-agentes.md)).

**O que é garantido**

- **Prazo:** 1 hora por padrão. A organização escolhe de 1 minuto a 24 horas, e o time só encurta. Uma conexão aberta também cai se o token dela vence sem ser renovado.
- **Cada credencial é superada pela seguinte.** Usar de novo uma já superada corta o acesso, suspende a sandbox e vai para a auditoria (`sandbox.access_reused`). Depois de retomar, as de antes são só recusadas e não derrubam a sandbox outra vez.
- **O banco guarda só hashes** das credenciais, e nenhum token ou credencial vai para log, auditoria ou mensagem de erro.
- **Apagar, suspender ou bloquear a pessoa** corta o acesso na hora, no terminal, no git e nas ferramentas; vale também quando o provedor de login tira o papel da pessoa. O que já estava em andamento no git ou numa ferramenta termina.
- **Duplicar, salvar como blueprint ou trocar de sandbox não leva a identidade**, nem se a home for copiada inteira.
- **A chave da plataforma pode ser trocada** sem recriar sandboxes nem recusar webhooks, desde que a anterior continue configurada durante a troca. Sem ela, os segredos antigos dos webhooks são recusados, e a troca vai para o log e a auditoria (`platform.key_changed`).
- **A sandbox que não guarda a credencial nova é percebida:** depois de 3 renovações seguidas com a mesma (`CP_AGENT_REPEAT_LIMIT`), o dono é avisado, e a auditoria registra `sandbox.access_repeated`.

**O que não é garantido**

- **O agente alcança o acesso da própria sandbox.** Ele roda com o mesmo usuário do `agentd`: pode usar o git e as ferramentas em nome dela, que é o esperado, mas também ler o token e a credencial e enviá-los a um destino liberado. O token só serve onde o Relay é alcançável, e uma credencial copiada nem sempre é percebida, como dizem os dois itens seguintes.
- **Uma cópia serve por algum tempo.** Se a cópia e a sandbox renovam, cada uma com a credencial nova que recebe, menos de duas vezes o prazo do token. Se a cópia renova uma vez só, ela pode não ser percebida; se leva apenas o token, nunca é. Nos dois casos, serve até o token vencer.
- **Se a sandbox não consegue gravar a credencial, uma cópia não é distinguida dela**, e serve até alguém agir. O agente pode causar isso, porque é dono da pasta. A plataforma avisa, mas não corta o acesso, e suspender e retomar não basta: veja [como cortar](../operations/chave-dos-agentes.md#cortar-uma-cópia-que-não-foi-percebida).
- **Uma cópia usada com a sandbox desconectada só é percebida quando a verdadeira voltar** a renovar.
- **Se o Relay reiniciar, ele esquece as revogações.** O limite passa a ser o prazo do token. O git e as ferramentas continuam recusados, porque o control plane confere o estado da sandbox.
- **Imagens antigas**, com um `agentd` que não renova, usam um token de 30 dias, que fica no ambiente do container. Apagar, suspender e bloquear o recusam do mesmo jeito. Desligue-o com `CP_AGENT_BOOT_TOKEN_TTL=0` quando não houver mais nenhuma.

### Uso

O [painel de uso](../operations/uso.md) guarda quem usou, quando e por quanto tempo, para somar ([ADR 0024](../adr/0024-medir-o-uso.md)).

- **Só saem totais.** A API e o CSV nunca trazem nome, e-mail ou id de pessoa, nem sandbox, título, sessão ou repositório. Um teste compara as chaves da resposta e as colunas do arquivo com uma lista fechada.
- **Cada um vê o próprio uso.** O de um time é do maintainer, do auditor e do administrador; para os demais, o time não existe (404). O da organização é do auditor e do administrador.
- **Não é anonimato:** num time de uma pessoa só, o total é o uso dela. A tela não mostra os dias de um time, mas quem o vê chega a eles, e até às horas, consultando a API um período por vez: num time pequeno, isso equivale a ver quando a pessoa trabalhou. Limitar o período não impediria, porque janelas que se sobrepõem dão o mesmo.
- **Exportar o que não é só seu vai para a auditoria** (`usage.export`), e um token precisa do escopo `usage:read`, que `audit:read` não inclui.
- **O custo segue as mesmas regras.** É o reservado vezes um preço da organização ([ADR 0028](../adr/0028-custo-do-recurso-reservado.md)), só em totais. O de uma sandbox é o uso de uma pessoa: só o dono o vê, nem a administração. O preço não é segredo, porque o próprio custo o revela por divisão.
- **Só a administração muda o preço e o [orçamento de um time](../operations/orcamento.md)**, com o valor de antes e o de depois na auditoria (`budget.price`, `budget.team`). Um token só os lê. Os avisos do orçamento levam o total do time, nunca quem gastou.
- **O registro é apagado depois de 400 dias**, ou do prazo que a organização definir. Até lá, sobrevive à exclusão da sandbox e do time.

### Tokens de API

Um token deixa um script agir como a pessoa, com um pedaço das permissões dela ([ADR 0013](../adr/0013-tokens-de-api-pessoais.md), [como usar](../development/api-tokens.md)).

- **Desligados de fábrica.** O administrador liga, escolhe a validade máxima (90 dias, até 365), vê os de todos e revoga. Desligar ou encurtar vale no pedido seguinte, também para os que já existem.
- **Permissões do momento.** Quem é bloqueado, rebaixado ou tirado de um time perde o acesso também pelo token.
- **Senha redefinida apaga os tokens** da pessoa: quem tinha a antiga pode ter criado um. Desfaz também as contas de chat ligadas. Ao trocar a própria senha, ela escolhe se corta os dois.
- **Login recente**, para quem entra por um provedor externo: sem entrar nos últimos 30 dias (a organização muda o prazo; 0 desliga), os tokens e a [conversa pelo chat](../operations/conversa-pelo-chat.md) param, e entrar de novo os reativa. Para o chat, vale mesmo com os tokens desligados. Continuar conectado não conta: um login mais longo que esse prazo não os mantém.
- **Escopo por recurso**, em leitura e escrita, conferido na rota e na autorização. O fim da tela das sessões, onde pode haver um segredo impresso, só vai com `sandboxes:write`. A rota que não declara escopo recusa tokens. O terminal, os anexos, o preview, as credenciais, os próprios tokens, as pessoas, os times e a configuração da plataforma nunca os aceitam. Um token também não troca a conta de código de uma sandbox, gatilho ou agendamento; ao criar, escolhe só entre as da própria pessoa.
- **O valor aparece uma vez.** O banco guarda o SHA-256 e os 4 últimos caracteres, os registros cobrem `rat_...`, a restauração de um backup apaga todos, e a memória dos agentes recusa notas com um. O preview tira do pedido um token da plataforma, para ele não chegar ao programa da sandbox.
- **Auditoria:** criar, revogar e mudar as regras, e toda ação feita com um token, com o nome e o ID dele.
- **Um token recusado nunca vira sessão**: com o cabeçalho dele, o cookie é ignorado. A API não tem CORS.

> **Quem sai da empresa:** sem o [SCIM](../operations/contas-pelo-provedor.md), a plataforma não é avisada quando alguém é desligado no provedor de login; com ele, o corte é na hora, os tokens são apagados e as contas de chat, desligadas. Um rebaixamento só chega no próximo login, a não ser o de quem administra por um grupo do SCIM, que vale na hora. Até o prazo do login recente acabar, o token segue valendo, com o papel do último login; o navegador, até a validade do login. Aumentar qualquer um dos dois aumenta essa espera. **Bloqueie a pessoa em Configurações → Acesso**: corta na hora o navegador, os tokens e o chat.

> **O que o escopo não limita:** quem pode criar sandboxes, gatilhos, agendamentos ou blueprints pode fazer um agente agir com as contas da pessoa, e com as variáveis dela nas sandboxes e nos gatilhos que já as recebem. Trate um token de escrita como uma senha.

### Webhooks de saída (T1, T10)

O control plane faz pedidos a endereços escolhidos por quem usa a plataforma, e os eventos saem da rede ([ADR 0015](../adr/0015-webhooks-de-saida.md), [como usar](../development/webhooks.md)).

- **Desligados de fábrica.** O administrador liga e pode limitar os destinos a uma lista. Desligar para tudo na hora e descarta a fila.
- **Rede interna fora do alcance.** O IP é conferido no momento da conexão, depois do DNS. Só passam os da internet: ficam de fora loopback, redes privadas, link-local, CGNAT, multicast, as faixas reservadas e o IPv4 embutido em IPv6. Só `https`, sem credencial no endereço, sem seguir redirecionamento e sem as variáveis `HTTP_PROXY`. A exceção é da instalação (`CP_WEBHOOK_ALLOWED_CIDRS`), e os endereços de metadados das nuvens não abrem nem com ela, que também não aceita as faixas IPv6 que embutem um IPv4 nem uma maior que `/48`. Com `CP_WEBHOOK_PROXY`, quem barra os destinos internos é o proxy.
- **Não serve para olhar a rede.** O motivo de uma falha vem de uma lista fixa, um endereço interno responde o mesmo que um nome que não existe, e o que o destino respondeu não é guardado nem mostrado. Sem uma resposta HTTP, a duração também não aparece.
- **Alcance conferido na entrega.** Pessoal, só o que é da pessoa; de time, criado por um maintainer; da organização, por um administrador. Quem é bloqueado, vira auditor ou sai do time para de receber, inclusive o que já estava na fila, que é apagado sem ser enviado, e deixa de ler os corpos no histórico. O mesmo vale para o que sai do time: conta o time de agora da sandbox e do gatilho, ou o último do que foi apagado. Sem saber de quem é, não sai.
- **Um time pode ser fechado** (`noWebhooks`): o que é dele não sai pelos webhooks do time nem pelos pessoais. Só restringe: se a organização desligou os webhooks, nenhum time os liga.
- **O mínimo no corpo.** Ids, estado, repositório, endereços e dono. A saída do terminal, as instruções, o texto do agente e as mensagens de erro nunca vão. O título e o nome da sessão só vão no webhook pessoal.
- **Assinatura** HMAC-SHA256 com horário. O segredo fica no cofre, aparece uma vez e não vai para os registros, a auditoria nem o histórico. O endereço, que pode ter uma credencial no caminho, só aparece para quem criou; os outros veem o domínio.
- **Uma pessoa não atrapalha as outras:** há limite de webhooks por pessoa e de entregas ao mesmo tempo por destino, por pessoa e no total, e a fila se reveza entre as pessoas.
- **Auditoria:** criar, mudar, apagar, trocar o segredo, testar, reenviar, o desligamento pela plataforma e as regras (`webhook.*`).
- **Fora do alcance dos tokens de API.**

> **O que os de time e da organização mostram a mais que a tela:** `task.*` e `change.opened` contam que existe uma tarefa, o estado, o projeto e a issue dela, também de tarefas que a tela não lista para o maintainer ou o administrador. É o uso principal desses webhooks, e a tela avisa ao escolher o alcance. Um time que não aceita isso fecha os dele com `noWebhooks`; os da organização continuam.

> **O que resta:** com um proxy, a diferença entre "não respondeu" e "falha de TLS" ainda diz se algo atende num nome interno que o proxy deixe passar. Um NAT64 com prefixo próprio da rede parece um endereço comum: a plataforma não o reconhece, e quem tem um precisa barrar os metadados nele. E quem tem um webhook leva para fora, sem ninguém aprovar, que repositórios e merge requests existem no alcance dele. Se isso for um problema, limite os destinos aos da organização. E o que já foi entregue não volta.

### Perfis e skills

O texto de um perfil chega a agentes que agem com a conta de outras pessoas ([ADR 0016](../adr/0016-perfis-e-skills.md), [como usar](../operations/perfis-e-skills.md)).

- **Quem escreve:** o administrador, na organização; ele e os maintainers com `maintainersEdit`, no time; cada pessoa, no próprio. O agente não tem ferramenta para isso, e um token de API só alcança o perfil do dono.
- **Quem recebe vê** autor, data, hash e conteúdo, em texto puro: um comentário HTML ou um link disfarçado não some na formatação. Pode dispensar as skills que não forem obrigatórias.
- **O perfil pessoal é privado**, também para o administrador. A auditoria registra a mudança (`profile.personal_*`), e o detalhe só aparece para a pessoa.
- **Scripts e comandos automáticos** são recusados por padrão. A detecção cobre `#!`, extensões de script, `hooks`, `allowed-tools` e comandos embutidos em qualquer ponto do `SKILL.md`, inclusive no cabeçalho. Um `---` no meio do cabeçalho e um segundo `SKILL.md` são sempre recusados, porque um agente pode lê-los de outro jeito. Não cobre um texto que convença o agente a rodar algo. Contra isso valem as permissões da sessão e o isolamento.
- **Importação:** o pacote é lido só em memória, com limite antes e depois de descompactar. Links, caminhos para fora, binários e arquivos demais são recusados.
- **Entrega:** a sandbox recebe só o dela, porque o Relay a identifica pelo token e o control plane escolhe o perfil pelo dono e pelo time. Quem sai do time deixa de receber na partida seguinte.
- **O conteúdo nunca vai** para os registros nem para a auditoria, que guardam nome, versão e hash. O motivo de uma falha é escrito pela sandbox: vai para a atividade dela, no máximo uma vez por hora, e o registro do control plane só leva o status.
- **O que a ordem dos níveis não garante:** "a organização prevalece" é uma instrução ao modelo, não um controle.

### Servidores MCP

Um servidor do cadastro junta uma credencial, um destino de rede e um texto de terceiros ([ADR 0051](../adr/0051-servidores-mcp-pela-plataforma.md), [como usar](../operations/servidores-mcp.md)).

- **A plataforma não entrega a credencial à sandbox.** O agente fala com o endereço local do `agentd`; o Relay identifica a sandbox pelo token, e o control plane acrescenta os cabeçalhos. O valor fica só no cofre, preso ao servidor para o qual foi escrito: mudar o endereço para outra origem exige escrevê-lo de novo. Se o servidor o repete numa resposta, descrição ou erro, a plataforma o troca por `***`, também sem o esquema e escapado.
- **Conferido a cada pedido:** se a sandbox recebe o servidor, se ele está ligado, as listas de destinos da organização, do time e do blueprint, e a ferramenta. A lista de permitidas vale na plataforma, não no agente. Desligar ou sair do time corta na hora.
- **Rede interna fora do alcance**, com a mesma trava dos webhooks: só `https`, IP conferido na conexão, sem redirecionamento. A exceção é da instalação (`CP_MCP_ALLOWED_CIDRS`), e os metadados das nuvens não abrem nem com ela.
- **Quem cadastra:** o administrador, na organização; ele e os maintainers, no time; cada pessoa, os próprios, se `profiles.personalMcp` deixar. Nenhuma rota aceita token de API, e o agente não tem ferramenta para isso.
- **Login de cada pessoa** ([ADR 0061](../adr/0061-login-de-cada-pessoa-nos-servidores-mcp.md)): desligado de fábrica (`profiles.mcpLogins`).
  - O token fica no cofre e só vai ao servidor para o qual foi pedido (`resource`). Mudar o endereço, o client ou o servidor de login desfaz as conexões.
  - O endereço de login vem do servidor, que é de fora. Quem cuida do servidor o aprova, com a página de login e, se for mais que o servidor, o alcance do acesso. A pessoa o vê antes de sair, e outro só vale com nova aprovação.
  - PKCE com S256, `state` de uso único preso à pessoa e à sessão, e um endereço de retorno para cada servidor MCP. O emissor é conferido se vem na volta, e é obrigatório de quem o anuncia ou põe a página de login em outra origem. **Não é conferido nos demais:** um servidor de login mal-intencionado e aprovado ainda pode desviar o código de um provedor de cadastro aberto que não manda `iss` ([o limite](../adr/0061-login-de-cada-pessoa-nos-servidores-mcp.md#limite-conhecido)). A volta redireciona sem nada do que veio na URL, e o nginx não a registra.
  - A descoberta passa pela mesma trava de rede, com limite de tamanho e de tempo. Um pedido com segredo não segue redirecionamento.
  - Só as sandboxes do dono o usam, e ele para na que outra pessoa conduz ou já conduziu. Tarefas pedem a escolha da pessoa.
- **O teste não repete a resposta do servidor:** só o motivo, de uma lista fixa, ou os nomes e as descrições das ferramentas, em texto puro.
- **Tarefas sem ninguém por perto** só usam o servidor em que alguém ligou isso. A origem da sandbox a plataforma sabe; a sessão é dita pela sandbox, e por isso, na dúvida, conta como tarefa.
- **Limites:** tamanho e tempo por pedido, quantos por perfil e 8 pedidos ao mesmo tempo por sandbox, um por mensagem: um lote é recusado. Um servidor que inventa ferramentas gera um aviso só, até alguém testar, e as recusas na auditoria têm teto por hora.
- **A auditoria** guarda servidor, ferramenta e sessão (`mcp.use`), nunca os argumentos nem a resposta. Se outra pessoa já conduziu a sandbox, o registro traz o nome dela. O dos servidores pessoais (`mcp.personal_use`) só a pessoa lê.

> **O que resta:** um servidor que codifique a credencial antes de repeti-la a leva à sandbox, e um valor de menos de 8 caracteres não é trocado. O texto que o servidor devolve chega ao agente e pode tentar convencê-lo; o aviso que vai junto é uma orientação. Um agente pode mandar o que lê na sandbox como argumento de uma ferramenta liberada: cadastre só servidores em que se confia. Com a credencial fixa, do lado do servidor todos usam a mesma conta, inclusive quem [conduz a sessão](../adr/0034-conduzir-a-sessao.md) de outra pessoa, com os servidores dela. E uma ferramenta que muda de descrição é avisada, não bloqueada.

### Papéis e times

Uma instalação é uma organização, com times. A pessoa tem um papel na organização e um em cada time de que participa ([ADR 0011](../adr/0011-times-e-autorizacao-central.md)).

| Papel | O que faz |
|---|---|
| `admin` | Administra a plataforma, cria e apaga times. Vê que as sandboxes existem, suspende e apaga; **não entra** no terminal, nos anexos, nas mudanças nem no preview de outra pessoa |
| `auditor` | Só lê a auditoria, sem o texto das sessões. Não cria nem opera agentes, nem participa do que é de um time |
| `dev` | Usa a plataforma |
| `maintainer` (do time) | Cuida dos membros do time, suspende e apaga o que é dele. Altera, retoma e executa só com `maintainersEdit` |
| `member` (do time) | Vê o que é do time e põe nele o que é seu |

Sandbox, gatilho, agendamento, blueprint salvo e nota são pessoais, a não ser que o dono os ponha num time. O dono continua o mesmo, e a credencial usada é a dele ou, se ele escolher, a [conta de código do time](../operations/contas-de-time.md).

| | Dono | Maintainer | Membro | Admin | De fora |
|---|---|---|---|---|---|
| Ver a sandbox do time | sim | sim | sim | sim | não |
| Terminal, prints e preview | sim | não | não | não | não |
| Mudanças e anexos | sim | convidado, se o dono os mostrar | convidado, se o dono os mostrar | não | convidado, se o dono os mostrar |
| Convidar alguém para ver uma sessão | sim | não | não | não | não |
| Ver a sessão, sem digitar | sim | convidado | convidado | não | convidado, se a organização deixar |
| Digitar na sessão | sim | convidado, por minutos, se a organização ligar | convidado, por minutos, se a organização ligar | não | não |
| Sugerir um texto ao agente | — | convidado com esse nível | convidado com esse nível | não | convidado com esse nível, se a organização deixar |
| Ler, aceitar e recusar sugestões | sim | não | não | não | não |
| Atividade da sandbox do time | sim | sem o texto das sessões | sem o texto das sessões | não | não |
| Suspender e apagar a sandbox | sim | sim | não | sim | não |
| Renomear e retomar a sandbox | sim | com a regra | não | não | não |
| Ver gatilho, agendamento e nota do time | sim | sim | sim | não | não |
| Alterar gatilho, agendamento e nota; executar agendamento | sim | com a regra | não | não | não |
| Repositório, blueprint, permissões do agente e time do agendamento | sim | não | não | não | não |
| Apagar gatilho e agendamento | sim | sim | não | sim | não |
| Apagar nota | sim | sim | não | não | não |
| Orçamento e limite de ligadas do time | — | ver | não | ver e mudar | não |
| Custo da sandbox | sim | não | não | não | não |
| Segredo do gatilho e quem o aciona | sim | não | não | não | não |
| Editar blueprint do time, ligar o teste e a atualização dele e ver a saída | sim | com a regra | não | sim | não |
| Criar webhook do time | — | sim | não | não | não |
| Ver que o webhook do time existe, e apagá-lo | sim | sim | não | sim | não |
| Editar, testar e ver o histórico do webhook | sim | não | não | não | não |

"Com a regra" é `maintainersEdit`, explicada abaixo; "convidado", quem [recebeu um convite do dono](#acompanhar-uma-sessão). Repositório, blueprint e permissões de um gatilho não mudam depois de criado.

- O que a pessoa não alcança responde 404, como se não existisse.
- **Regra ajustável**: `maintainersEdit` (desligada) deixa os maintainers alterarem, retomarem e executarem o que é dos colegas de time. A organização a define, e o time pode desligá-la, nunca ligá-la contra a organização. **Quem a liga deixa os maintainers fazerem agentes agir com a conta de outra pessoa**: as instruções que um maintainer escreve num gatilho ou agendamento rodam com o login, os tokens e as variáveis que o dono escolheu para ele.
- **Blueprint de time**: quem edita um blueprint do time (quem o criou, um administrador ou, com a regra, um maintainer) executa scripts nas sandboxes de quem o usa. Usar o blueprint de alguém é confiar nessa pessoa.
- **O teste de um blueprint usa a conta de quem a emprestou, e só para ler.** Quem edita escreve os comandos que rodam na sandbox de teste, então ela não recebe variáveis, login nem perfis, o `push` é recusado e ninguém entra nela. Cada pessoa só empresta a própria conta, e o repositório precisa ser aceito pelas regras do time ([ADR 0030](../adr/0030-manutencao-dos-blueprints.md)). A atualização automática roda com a conta de quem a ligou, e só com os arquivos que essa pessoa aceitou: se outra os muda, ela para até a dona da conta confirmar ([guia](../operations/manutencao-dos-blueprints.md#quando-ela-para)).
- **O workspace que veio de um time não sai dele.** Cada sandbox e cada blueprint salvo guardam de que time veio o conteúdo (`originTeam`), e a marca acompanha a sandbox quando ela é trocada por outra, retomada ou entregue por uma reserva. Salvar, duplicar ou aprovar uma proposta põe a cópia nesse time. Se a pessoa não é mais dele, se o time foi apagado ou se o conteúdo juntou o de mais de um time, a cópia fica só com ela; nunca vira de toda a organização. Se o conteúdo foi lido com a [conta de código do time](../operations/contas-de-time.md) (`accountTeam`), a regra é mais estrita: só quem é do time agora salva ou usa a cópia, inclusive quem a criou, e trocar a conta da sandbox não tira a marca. Nenhuma das duas marcas alcança o que a pessoa copia à mão pelo terminal ou pelo git.
- **Texto das sessões**: perguntas e andamento do agente, pedidos de variável, instruções e títulos de notas aparecem na auditoria só para o dono e para quem fez a ação. Os outros leitores veem que a ação aconteceu, com `detailHidden`. O título dos vínculos da sandbox, escrito pelo agente ou vindo do evento, também é só do dono (`titleHidden`); a referência, o endereço e o título da própria sandbox, pelo qual o time a reconhece, continuam visíveis. A lista do que é aberto fica em `internal/controlplane/audit.go`; ação nova nasce oculta.
- **O administrador não vê a atividade** da sandbox de outra pessoa: para saber quem fez o quê, há a auditoria.
- Quem age aparece na auditoria: executar o agendamento de um colega registra quem pediu, e a execução na hora marcada, a plataforma.
- A conta bloqueada, ou que virou auditora, deixa de emprestar credenciais: o git das sandboxes dela para de receber o token, e o agente que ficou ligado não escreve mais nas issues. Nada volta a rodar com ela: sandbox, tarefa e agendamento não iniciam nem são retomados, nem por um maintainer, e as reservas dos gatilhos são apagadas. As sandboxes que já estavam ligadas continuam até alguém as suspender.
- Sair do time, ou o time ser apagado, devolve os recursos ao dono; nada é apagado.
- A organização nunca fica sem administrador: a plataforma não rebaixa nem bloqueia o último ativo. Se o SSO mandar rebaixá-lo no login, ele continua administrador, e isso vai para a auditoria (`person.last_admin`) e para o log.
- **Risco: um administrador pode tomar a plataforma.** Os administradores têm o mesmo poder, e um deles pode bloquear ou rebaixar todos os outros. Como último ativo, ele resiste ao rebaixamento pelo SSO. Para resolver:
  1. Veja na auditoria quem bloqueou quem (`person.access`) e se o SSO já tentou rebaixá-lo (`person.last_admin`).
  2. Com acesso ao banco, devolva o papel a alguém de confiança: `UPDATE users SET role = 'admin', admin_group = '', disabled = false, blocked_by_admin = false, blocked_by_provider = false WHERE email = 'pessoa@example.com';`.
  3. Essa pessoa entra e bloqueia o outro em **Configurações > Acesso**. Sendo dois, o SSO também volta a poder rebaixá-lo. Se o papel dela vem do SSO, dê a ela o de administrador lá antes: ele é refeito a cada login.

  Só quem opera a instalação faz o passo 2: a plataforma não tem um caminho para isso, de propósito.
- O SSO da instalação só distingue administrador e dev. Ele não cria auditores, e refaz o papel a cada login: para ter um auditor, use uma conta da plataforma ou um provedor sem papel nem grupo de administrador configurado.
- Ligar um grupo do provedor a um time nunca dá o papel de administrador. Um grupo só o dá por uma opção à parte, desligada de fábrica, também quando os grupos vêm por SCIM.
- Mudanças na organização, em times, membros e papéis vão para a auditoria.

### Acompanhar uma sessão

O dono pode deixar outra pessoa ver uma sessão, sem digitar ([ADR 0021](../adr/0021-compartilhar-sessao.md), [guia](../operations/compartilhar-sessao.md)).

| Regra | Onde é imposta |
|---|---|
| Só o dono convida, vê os convites e os encerra | `ShareSession`, em `authz.go` |
| O convite é de uma sessão. A rota recebe o id dele, e nunca o da sandbox | `api/shares.go`; um teste passa por todas as rotas do servidor e falha se uma nova não disser quem entra |
| O administrador só vê a sessão se o dono o convidar pelo nome. O convite ao time não o alcança, e quem passa a administrar perde o que veio pelo time | `canBeGuest`, em `authz.go`, e `by_name`, no convite |
| O auditor não é convidado, e quem vira um perde o acesso | `relations`, em `authz.go` |
| Quem acompanha não digita nem redimensiona | O control plane não repassa o que recebe, e o canal do Relay só tem um sentido. O cliente só de leitura do tmux é uma camada a mais, dentro da sandbox do dono |
| O que o agente copia não vai para quem acompanha | O `agentd` anexa com um tipo de terminal sem esse recurso, e a interface não o atende |
| O convite acaba com o prazo, o time, o bloqueio, a política, a sessão ou a sandbox | O pacote `sharing` fecha as conexões na hora e confere todas a cada 15 segundos. Sair do time apaga o convite no banco, por chave estrangeira |
| O convite não passa para outra sessão com o mesmo nome | Ele guarda quando a sessão nasceu, e só vale para ela. Sem a sandbox conectada para confirmar, a tela não abre |
| Sem o banco, ninguém continua vendo por muito tempo | Cada conferência espera no máximo 10 segundos, e quem passa de um minuto sem confirmação é desconectado |
| Descobrir quem tem conta pelo convite | O e-mail desconhecido e o de quem a política não deixa convidar recebem a mesma resposta |
| Token de API não compartilha, não acompanha, não lê mudanças nem anexos, não abre o preview e não conduz | Nenhuma das ações está em `scopes.go` |

Com o nível de sugerir ([ADR 0025](../adr/0025-sugerir-na-sessao.md)), a pessoa escreve um texto, e o dono decide:

| Regra | Onde é imposta |
|---|---|
| Sem o aceite do dono, nada é digitado | Só `Accept`, em `sharing/suggest.go`, chama a sandbox |
| O dono aceita o texto que leu | O texto é guardado na forma final e não muda. O aceite devolve o SHA-256 dele, conferido na mesma escrita que reserva a sugestão |
| O texto não esconde nada nem vira comando | `SuggestionLine`: uma linha, com o nome na frente, sem caracteres invisíveis, de direção ou de controle, e sem credencial |
| O Enter não responde a um pedido de permissão | O `agentd` só digita com o agente parado e confere de novo antes do Enter. Sem um adaptador que saiba dizer isso, ele recusa |
| Uma sugestão é digitada no máximo uma vez | A reserva no banco aceita um pedido só, e uma entrega sem resposta não é repetida |
| Quem perdeu o convite não tem mais nada a ser aceito | O convite é conferido ao aceitar, antes e depois da reserva. Baixar o nível ou desligar a regra retira as que esperam |
| O texto não vaza | Auditoria, registros, avisos e webhooks não o trazem. A auditoria também não traz o resumo: de um texto curto, ele deixa adivinhar |
| Uma pessoa não enche o painel do dono | 3 esperando por convite, 10 por sessão e 20 por hora por pessoa, contadas no banco |

**O que o aceite não garante:** que o pedido seja bom. O agente o cumpre com as contas do dono. E o estado do agente vem da sandbox: um programa comprometido nela pode mentir que ele está parado.

O dono também pode mostrar as mudanças e os anexos ([ADR 0042](../adr/0042-mudancas-e-anexos-no-convite.md)), uma permissão para cada, e a pessoa só lê:

| Regra | Onde é imposta |
|---|---|
| O convite nasce sem nenhuma das duas | Colunas próprias no convite, vazias. Convidar de novo não as muda |
| Só com a regra da organização, e o time só fecha | `sharing.changes` e `sharing.attachments`, conferidas ao ligar e a cada leitura. Desligar a regra apaga a permissão, e ligar de novo não a devolve |
| A permissão é da sandbox no time em que ela estava | O convite guarda o time. Se a sandbox muda de time, a permissão é apagada |
| O corte interrompe o que já começou | Cada leitura fica registrada como uma tela aberta, em `sharing/watch.go`. O fim do acesso cancela a leitura na sandbox e a escrita ao navegador, e a conexão é abortada: um pedaço não passa pelo arquivo inteiro |
| Só os anexos da conversa do convite | O `agentd` guarda cada um na pasta da sessão, com o nascimento dela, e só abre arquivo comum dessa pasta, sem seguir links. O control plane confere a lista: quantidade, tamanho, ids repetidos e caracteres escondidos no nome |
| O anexo não roda na origem da plataforma | Sempre `application/octet-stream`, para baixar, com `nosniff` e CSP `sandbox` |
| O que os agentes receberam e rodaram não aparece | `guestChanges` monta a resposta com a lista do que pode ir, sem o diário |
| Muita gente lendo não ocupa a máquina do dono | Pedidos iguais usam uma consulta só, com no máximo duas por sandbox e 6 leituras por pessoa, em `sharing/reads.go` |
| A auditoria não traz conteúdo | Quem ligou, desligou e baixou, com quem e quando, e o motivo quando foi a plataforma |

E pode abrir o preview de uma porta ([ADR 0050](../adr/0050-preview-no-convite.md)), se a organização ligar a regra. A pessoa usa a aplicação como o dono usaria:

| Regra | Onde é imposta |
|---|---|
| Uma pessoa, uma porta, e nada vem com o convite | `OpenSharedPreview`, em `authz.go`, e a porta guardada no convite. Outra porta, mesmo com o cookie, não abre |
| O endereço não funciona repassado | O cookie diz a pessoa, o login, o convite e a porta. Sem ele, `/shared-sessions/{id}/preview` confere de quem é o convite. O link serve uma vez, em até um minuto, a quem o usar primeiro |
| O corte alcança o que já está aberto | Cada login tem uma visita, em `sharing/preview.go`, e os pedidos e WebSockets caem com ela. Um teste para cada motivo de fim, também com o banco fora por instantes |
| A aplicação não recebe nada da plataforma | `preview/guest.go` e `stripCookies` tiram os cookies, o endereço de rede e o do convite, inclusive do `Referer` |
| Um preview não usa outro com o cookie da pessoa | No endereço do convite, `foreign` recusa o pedido que parte de outra página. No do dono, `neighbor` recusa o que parte de um convite ou de outra sandbox. **Sobra** o `GET` sem `Origin`, como o de uma imagem, no do dono: quem o faz não lê a resposta |
| Um preview não planta um cookie da plataforma | O prefixo `__Host-`, em `webcookie`, com HTTPS. A resposta da aplicação perde o `Domain` e os cookies com esses nomes |

**O que não dá para garantir ao mostrar as mudanças:** o repositório é da sandbox, e o diff traz o que qualquer sessão dela mudou, também sem commit: um `.env` fora do `.gitignore` aparece. Qualquer programa da sandbox também pode pôr um arquivo na pasta de anexos. A tela diz as duas coisas. O que foi baixado não volta.

Com o controle ([ADR 0034](../adr/0034-conduzir-a-sessao.md)), a pessoa digita. **Isso empresta a conta do dono**, e por isso vem desligado:

| Regra | Onde é imposta |
|---|---|
| Só com a regra da organização, e o time só fecha | `sharing.drive`, `sharing.driveSeconds` e `sharing.driveIdleSeconds`, conferidas ao dar, ao assumir e a cada 15 segundos. Mudar a regra corta na hora |
| Só o dono dá, a quem divide um time com ele e está vendo a sessão | `GiveControl`, em `sharing/drive.go` |
| Uma pessoa por vez em cada sandbox | Um índice único no banco |
| Depois do corte, nenhuma tecla passa | `Drive.Type` confere o controle e o prazo a cada mensagem, e quem corta espera a que está passando |
| O dono retoma ao digitar | O Relay corta antes de repassar a tecla dele |
| Ninguém conduz sem o dono | O Relay só abre o canal com o terminal do dono aberto, confere que ele responde e fecha quando ele sai |
| Aba esquecida não vale como dono presente | O control plane encerra o controle quando o login que está com a sessão aberta passa `sharing.driveIdleSeconds` sem uso, em `sharing/presence.go`. A tecla confere esse prazo, e sem resposta do banco ela não passa ([ADR 0055](../adr/0055-dono-ausente-e-relay-antigo.md)) |
| O controle não abre mais nada | Canal próprio, só com teclas e tela. As rotas da sandbox continuam só do dono |
| Os commits dizem quem conduziu | A primeira tecla é gravada antes de passar, e o que parece resposta automática do terminal não passa. O rodapé e a auditoria do push são do servidor; a linha do commit, da sandbox |
| O que se digita não é gravado | A auditoria traz quem, quando e o motivo do fim |

**O que o controle não garante:** a pessoa tem um shell com as contas do dono. O que ela leu, publicou ou deixou rodando não se desfaz ao retomar. O sinal de uso vem do navegador do dono: ele protege do esquecimento, e não de quem já controla aquele navegador.

**O que não dá para garantir ao mostrar a tela:** a pessoa vê, e pode gravar, tudo o que aparecer na tela, inclusive um segredo. Encerrar o acesso não desfaz isso.

### Gravar uma sessão

A pessoa grava a saída do próprio terminal para rever depois ([ADR 0064](../adr/0064-gravar-sessoes.md), [guia](../operations/gravar-sessoes.md)).

| Regra | Onde é imposta |
|---|---|
| Nasce desligada, e o time só restringe | `EffectiveRecording`, conferida ao começar e a cada 15 segundos enquanto grava |
| Só a dona grava, abre, baixa e apaga | `RecordSession`, `ReadRecording` e `DeleteRecording`, em `authz.go`, sem exceção para administrador ou maintainer. Para os demais, a gravação é 404 |
| Quem administra vê só que ela existe | `Stored` não traz a sandbox, a sessão nem os títulos |
| Token de API e agente não gravam nem leem | Nenhuma das ações está em `scopes.go` |
| Ninguém é gravado sem aviso | O aviso vai a quem acompanha antes de o gravador ligar, e quem entra o recebe antes da primeira tela. Quem não o recebe tem a tela fechada, e também quem tem uma página de antes do aviso, que não declara mostrá-lo |
| As teclas não são gravadas | O gravador só lê o canal da tela, o mesmo de quem acompanha |
| Segredos conhecidos não são guardados | Apagados antes de cifrar, também partidos em pedaços. A sandbox só recebe um valor depois de o filtro conhecê-lo |
| A gravação não age em quem a revê | Só ficam texto, cor, cursor e apagar. Link, título e área de transferência saem ao gravar, e o reprodutor não obedece a eles nem envia nada |
| Uma cópia do banco não basta para ler | AES-256-GCM, com uma chave por gravação, cifrada por outra que só está no cofre. Um bloco trocado de lugar não abre |
| A sandbox não enche o banco | Limites por gravação, por pessoa e da instalação, e no máximo 1 MB por segundo lido de cada sessão |
| O terminal não atrasa | O gravador é mais um espectador: atrasado, ele perde trechos, e a sessão segue |
| Apagada, não volta | O backup não leva gravações nem a chave |
| A auditoria não conta o que a tela mostrou | Começar, parar, ver, baixar, apagar e vencer, só com quem e onde |

**O que não dá para garantir:** um segredo que a plataforma não conhece, curto, cortado, codificado de outro jeito ou com algo desenhado no meio fica na gravação. Quem opera a instalação e tem o banco e o cofre consegue ler. E a gravação não prova nada: a sandbox controla a própria tela.

### Passar o trabalho adiante

O dono oferece o trabalho de uma sandbox, e a outra pessoa continua numa sandbox dela ([ADR 0027](../adr/0027-passar-adiante.md), [guia](../operations/compartilhar-sessao.md#passar-adiante)).

| Regra | Onde é imposta |
|---|---|
| Só o branch, o título e o resumo mudam de mão | Nenhum volume é copiado. A sandbox nova nasce por `CreateSandbox`, que só lê contas, variáveis e login de quem cria |
| Só o dono oferece, e só quem recebeu responde | `HandOffSandbox` e `AnswerHandoff`, em `authz.go`. A oferta de outra pessoa é 404 |
| A oferta não abre a sandbox original | Quem recebe não vê nem o id dela |
| O que é de um time não sai dele | A função dos convites (`ShareTeam`) vale ao oferecer, ao aceitar e a cada conferência, e as marcas de time passam para a sandbox nova |
| Nada é criado sem as duas pessoas aceitarem, nem duas vezes | `AcceptHandoff` apaga a oferta e grava a sandbox na mesma transação |
| Repositório, branch e título não vêm de quem aceita | O servidor os tira da oferta; um campo a mais no pedido é recusado |
| O que falta enviar não passa despercebido | O control plane pergunta de novo à sandbox. Sem resposta, trata como faltando |
| O resumo e o título não escondem nada | O servidor recusa caracteres invisíveis, formatos de credencial e os valores das variáveis salvas do dono. A tela mostra os dois antes, em texto puro: o agente pode ter escrito o título |
| O branch oferecido é o do repositório gravado | O agentd informa o `origin`, sem a credencial que a URL possa ter, e o control plane recusa se for outro ou se houver mais de um |
| O agente sabe que o texto é de outra pessoa | O servidor monta a primeira mensagem; o navegador só pede para usá-la |
| O texto do resumo não vaza | Auditoria, registros, avisos e webhooks não o trazem (o título aparece nos avisos), e a resposta à oferta o apaga da fila |
| Descobrir quem tem conta pela oferta | O e-mail desconhecido e o de quem a política não deixa receber têm a mesma resposta |
| Agente e token de API não passam trabalho nem aceitam | Nenhuma das ações está em `scopes.go`, e não há ferramenta para isso |

**O que não dá para garantir:** que o código e o resumo sejam bons. Os scripts do branch rodam com as contas de quem aceitou, como ao clonar qualquer repositório, e um resumo pode pedir algo hostil ao agente. Por isso a pessoa lê tudo antes, e o resumo só entra se ela quiser. Um segredo já commitado vai com o branch.

### Dividir uma tarefa entre agentes

Uma tarefa vira partes, cada uma com agente, sandbox e branch, e uma etapa final as junta ([ADR 0066](../adr/0066-tarefas-divididas.md), [guia](../operations/tarefas-divididas.md)).

| Regra | Onde é imposta |
|---|---|
| Nada começa sem a pessoa | O agente só grava uma proposta (`propose_split`), com texto e nada mais. Só quem é dono a confirma, e pelo navegador: tokens de API são recusados |
| Um agente não multiplica agentes | A sandbox de uma parte não propõe divisão, não é dividida nem trocada por outra. A organização limita as partes, e o time só diminui |
| Uma parte não pode mais que a origem | O teto da sandbox de origem (variáveis, rede e times) fica gravado e vale em cada parte |
| Vale a permissão de agora | Conta bloqueada, time, repositório, blueprint, limites e orçamento são conferidos em `CreateSandbox` quando cada parte nasce, e não só na confirmação |
| Uma parte só escreve no branch dela | O proxy do git recusa outro branch, tag ou exclusão, e o MR só sai do próprio branch |
| Uma parte não lê as outras | O proxy do git tira os branches das outras da lista do servidor, e só aceita o protocolo em que consegue filtrá-la. A etapa final vê os da própria tarefa |
| O relato de um agente é dado | Tem tamanho limitado, passa pela recusa de segredos e de caracteres invisíveis, e só chega à etapa final por uma ferramenta de leitura, marcado como não confiável. Nunca entra na primeira mensagem |
| Nenhuma parte nasce duas vezes | A parte e a sandbox dela são gravadas na mesma transação, com a versão da divisão |
| Cancelar alcança o que está nascendo | A mesma versão: a parte que ainda não nasceu não nasce, e a sandbox que estava subindo é desligada |
| Uma parte não deixa nada para as outras | Ela não nasce da cópia do repositório nem vira uma, porque a cópia guarda commits de outros branches; não muda o blueprint do repositório; e lê a memória dos agentes sem gravar nela |
| A etapa final junta o que foi conferido | Ela recebe o commit de cada parte, e não só o branch, e não junta o branch que já não o contém |
| O texto de um agente não dá ordens no servidor | O MR de uma parte é do agente também quando a pessoa manda abri-lo: leva a identificação dele, diz quem pediu, e os comandos do GitLab no texto são desarmados. O destino é o que a pessoa escolheu |
| As partes não tomam todas as vagas sozinhas | Elas param uma antes do limite da pessoa e do time. As outras sandboxes ligadas não entram na conta |

**O que não dá para garantir:** que o código das partes seja bom. Quem já soubesse o hash de um commit de outra parte poderia pedi-lo, se o servidor de código aceitar; a plataforma não mostra esse hash a nenhuma parte. A etapa final roda o código delas com a conta da pessoa, como ao juntar o branch de qualquer colega, e por isso o MR é revisado como os outros. Num repositório público, uma parte pode ler os branches das outras direto do servidor de código, sem credencial, se a rede da sandbox o alcançar.

### Réplica de reserva (T7)

Com a [reserva](../operations/alta-disponibilidade.md) ligada, uma réplica do control plane ou do Relay que perdeu a vez poderia continuar mostrando uma sessão a quem já não tem acesso, ou gravar por cima da outra:

- **Uma réplica fora do prazo não lê nem escreve nada pela rede**, em nenhum sentido, e termina. Vale também para a que ficou congelada e voltou.
- **O banco recusa a que perdeu a vez:** quem assume encerra as conexões dela e só começa depois de confirmar que não sobrou nenhuma.
- **O que foi revogado continua revogado:** a que assume lê do banco quem pode ver o quê, e nenhum acesso aberto passa de uma para outra. O Relay, que não fala com o banco, recebe com a vez os acessos de sandbox cortados no último dia, e os novos a cada renovação.
- **A vez do Relay só muda por quem tem o token interno** dos dois serviços, numa rota que a interface não publica. O endereço para onde o tráfego vai é conferido como IP e, no rótulo, como um pod do Relay.
- **A permissão nova no cluster é só um rótulo.** O control plane pode mudar `remote-agents.active` nas próprias réplicas e nas do Relay; uma política de admissão recusa qualquer outra mudança nos pods da plataforma.

### Temas e assets (T9)

Ver [07 — Frontend e temas](07-frontend-e-temas.md#segurança-dos-temas).

### Auditoria

- Log append-only de ações administrativas e de sessão.
- Registro de cada tool call do agente via hooks do client, quando suportado.
- Exportação para o SIEM.

## Credenciais e licenças

A plataforma **não fornece licença de LLM** neste momento. Os termos da Anthropic (página *Legal and compliance* do Claude Code, consultada em 2026-12-19) permitem que uma plataforma hospede o Claude Code desde que:

- o binário do Claude Code **não seja modificado**;
- a plataforma **não pague, revenda ou intermedeie** o uso em nome dos usuários finais;
- cada usuário autentique com a **própria** API key, assinatura ou provedor de nuvem;
- a plataforma **não colete, armazene nem intermedeie** credenciais ou tokens de sessão do Claude.ai; o login acontece pelo fluxo da própria Anthropic.

A empresa pode fornecer API keys ou credenciais de provedor para os **próprios funcionários**.

Consequências no desenho:

| Modo | Credencial | Onde fica |
|---|---|---|
| Interativo com assinatura | Login do usuário (`/login`), com **assento corporativo (Team/Enterprise) ou conta pessoal**, sem restrição | PVC `~/.agent-login` do usuário; o `agentd` lê só os ids da conta e da organização, e nada sai da sandbox |
| Interativo ou tarefa com API | API key do usuário ou da empresa, Bedrock ou Vertex | OpenBao, entregue por proxy ou env |
| Tarefa headless (webhook) | Somente API key ou provedor de nuvem | OpenBao |

- **Não guardar** o `claude setup-token` dos usuários no cofre da plataforma.
- **A memória dos agentes persiste entre sandboxes**: uma nota induzida por conteúdo malicioso influenciaria tarefas futuras. Por isso ela é de cada pessoa, o agente a recebe como referência (não como ordem), e cada gravação fica na auditoria. Notas com formato de credencial ou com o valor de uma variável da pessoa são recusadas. Risco que resta: uma nota geral pode levar detalhes de um repositório a sandboxes de outro, da mesma pessoa.
- **Notas de time**: chegam aos agentes de todas as sandboxes do time, mas só pessoas as escrevem; o que o agente grava é sempre pessoal.
- **Instruções do gatilho**: só o dono e, num time com `maintainersEdit`, os maintainers mudam, e o prompt diz que valem mais que o texto da issue. É uma orientação ao modelo, não uma barreira: quem limita o estrago continua sendo o isolamento da sandbox.
- **Contas pessoais são permitidas** (decisão de 2026-12-19). Risco aceito e registrado: com conta pessoal, o código sai por uma conta que a empresa não controla (retenção e termos são os do plano pessoal). A plataforma registra na auditoria qual modo de autenticação cada sessão usou, quando o client permitir identificar.
- 🔬 Confirmar com o jurídico e com a Anthropic antes de uso em escala: a política mudou várias vezes em 2026.

## Dados enviados ao LLM

O código e o contexto das sessões vão para o provedor de LLM configurado. Definir com segurança e jurídico:

- Provedor permitido (Anthropic direto, ou Bedrock/Vertex para residência de dados).
- Política de retenção do provedor.
- Repositórios que não podem ser usados com agentes.
