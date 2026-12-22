# Changelog

O que muda para quem instala e usa o Remote Agents. O formato segue o [Keep a Changelog](https://keepachangelog.com/pt-BR/1.1.0/), e as versões, o [SemVer](https://semver.org/lang/pt-BR/): em `0.x`, uma versão menor (`0.1` → `0.2`) pode quebrar compatibilidade. Como lançar, conferir e atualizar: [versões](docs/operations/versoes.md).

## [Não lançado]

A primeira versão. A plataforma funciona no ambiente local e no Kubernetes, mas ainda não está pronta para produção: veja [o que falta](docs/architecture/09-roadmap.md#situação-atual).

### Adicionado

- **Sandboxes** sob demanda no Docker e no Kubernetes: criar, suspender, retomar e apagar, com o workspace preservado, suspensão por ociosidade e limite por pessoa.
- **Recuperação de sandbox removida por fora**: se o container ou o StatefulSet sumiu, a interface diz o que houve, e **Retomar** refaz o ambiente sobre os volumes, com o código e as conversas. O que foi instalado fora do workspace se perde: [como funciona](docs/operations/backup.md#recuperar-uma-sandbox-removida-por-fora).
- **Sessões** do agente no navegador: terminal completo, anexos, status com prévia, busca e paleta "Ir para", linha do tempo do agente e diff dos arquivos. As conversas voltam depois de suspender a sandbox. Dá para encerrar uma sessão pela barra lateral, sem abri-la, ou pelo botão **Encerrar** do terminal. O título da sessão fica legível em qualquer largura: no celular e em telas médias, as ações que não cabem vão para o menu **…**. O que se digita enquanto o terminal conecta chega ao agente quando ele abre; numa reconexão, ou se a espera passar de 5 segundos, nada é enviado, e a tela avisa.
- **Agentes**: Claude Code e OpenCode em imagens próprias, e cadastro de outros pelo administrador. Eles têm memória entre tarefas e ferramentas da plataforma para relatar progresso, perguntar e pedir segredos. Dois agentes podem ter o mesmo comando, como o de produção e a cópia de homologação: cada um roda a própria instalação e guarda o próprio login. Blueprints feitos sobre uma imagem base antiga precisam ser reconstruídos para isso valer neles.
- **Duplicar** nas listas de Configurações: agentes, gatilhos, tarefas agendadas, webhooks, blueprints, skills, notas, times, tokens, contas de código e provedores de login. A cópia abre no formulário, sem os segredos, e só é gravada quando a pessoa salva; a do blueprint é feita na hora e abre no editor. O que age sozinho nasce pausado ou desligado; o gatilho, que não tem pausa, pede uma confirmação. Na API, `POST /webhooks` aceita `state: "paused"`.
- **Blueprints** em `devcontainer.json` e Dockerfile, salvos a partir de uma sandbox ou propostos pelo agente, com imagens construídas também no Kubernetes.
- **GitLab e GitHub**: clone, push e abertura de MR ou PR em rascunho com a conta da pessoa, sem o token entrar na sandbox. Cada pessoa conecta quantas contas usar, e a plataforma escolhe a do repositório; as que já estavam conectadas são importadas sozinhas. **Faça um backup antes de atualizar** uma instalação que já tem contas: a importação apaga o token do formato antigo, e uma versão anterior não lê o novo ([contas de código](docs/operations/versoes.md#contas-de-código)).
- **Repositórios liberados**: a organização, cada time e cada conta de código dizem em quais repositórios os agentes trabalham, todos ou só os escolhidos. Tirar um da lista vale na hora, sem apagar o trabalho, e a tela mostra antes o que é afetado. Na da organização e na do time, entram também as dependências que o git da sandbox lê pela plataforma, no mesmo servidor. Nova sandbox, gatilho e agendamento sugerem os repositórios das contas da pessoa. O que já existe continua em "todos"; na API, `POST /connections` passa a exigir `repositories`: [como usar](docs/operations/repositorios.md).
- **Automação**: gatilhos por issue, comentário e alertas (Grafana, Datadog e qualquer webhook), tarefas agendadas e sandboxes de reserva por gatilho.
- **Docker por sandbox**, isolado na microVM, e preview no navegador das portas que o agente sobe.
- **Login** por OIDC, e-mail e senha, Google e outros provedores, com os papéis `admin`, `auditor` e `dev`.
- **Times**: sandboxes, automações, blueprints e notas podem ser vistos por um time, com maintainers e membros. O terminal é só do dono, inclusive para o administrador.
- **Avisos** quando o agente precisa da pessoa, também pelo Google Chat.
- **Marca própria**: o R de prompt, feito da haste, do `>` e do `_` do terminal, no ícone da aba, no login e na barra lateral. O `>` acompanha a cor do tema da organização.
- **Administração** na interface: tempos, limites, destinos de rede liberados, temas da empresa e auditoria.
- **Economia de recursos** em **Configurações → Tempos e limites**: apagar as sandboxes suspensas que ninguém retoma, com aviso e data; limitar quantas cada pessoa deixa ligadas ao mesmo tempo; oferecer tamanhos de CPU e memória; e ver o efeito antes de salvar. Um time pode encurtar os prazos. A plataforma não suspende um agente no meio de um comando silencioso nem apaga uma sandbox esquecida com trabalho não enviado, e a pessoa pode fixar a sandbox ou mantê-la ligada por algumas horas. **Ao atualizar, nada disso liga sozinho**, com uma exceção: a sandbox de uma tarefa concluída que ainda tem trabalho não enviado agora ganha um aviso de 7 dias antes de ser apagada. Isso vale também para as que já estavam suspensas ao atualizar, porque não se sabe se tudo nelas foi enviado, e para as que pararam antes de a tarefa ser concluída. Ao retomar, a sandbox passa a usar os recursos atuais do blueprint, e não os de quando foi criada. No `PUT /api/v1/limits`, o campo que o pedido não traz fica como está.
- **Backup** do banco e dos segredos num pacote cifrado, com verificação e restauração para o Docker Compose e o Kubernetes: [como usar](docs/operations/backup.md).
- **Tokens de API** pessoais, com escopos e validade, para scripts e CI. O administrador os liga em **Configurações → Acesso**: [como usar](docs/development/api-tokens.md). A API está descrita em OpenAPI 3.1, em [`docs/api/openapi.json`](docs/api/openapi.json) e em `GET /api/v1/openapi.json`.
- **Webhooks**: eventos de tarefas, sandboxes, sessões e merge requests enviados a um programa seu, assinados no formato Standard Webhooks, com novas tentativas, histórico e exemplos em Go, Node, Python e shell. Nascem desligados; o administrador os liga em **Configurações → Webhooks**: [como usar](docs/development/webhooks.md).
- **Perfis e skills** da organização, do time e de cada pessoa, entregues a todo agente nas sandboxes, com histórico, prévia do que ele vai receber e importação. O perfil pessoal só a própria pessoa lê. Skills com scripts ou comandos automáticos nascem recusadas: [como usar](docs/operations/perfis-e-skills.md). Sandboxes criadas antes desta versão recebem as instruções, mas não as skills.
- **Acesso das sandboxes de vida curta**: cada sandbox usa um token de 1 hora, que ela renova sozinha, no lugar de um de 30 dias. O prazo é ajustável em **Configurações → Tempos e limites**, e o time pode encurtá-lo. A `AGENT_KEY` pode ser trocada sem recriar sandboxes nem recusar webhooks: [como fazer](docs/operations/chave-dos-agentes.md). As sandboxes que já existem continuam com o token antigo; quando ele vencer, retomar [recria o ambiente](docs/operations/versoes.md#acesso-das-sandboxes).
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

[Não lançado]: https://github.com/tarcisiojr/remote-agent/commits/main
