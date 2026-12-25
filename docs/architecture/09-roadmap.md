# 09 — Roadmap

## Situação atual

A plataforma completa roda no ambiente local com Docker Compose e, pelo chart Helm, numa [VM de teste](../../deploy/vm/README.md) com k3s, Calico e microVMs Kata. O chart também é testado num cluster kind descartável (`make kube-check`), e a atualização da última versão publicada, em outro (`make kube-upgrade-check`).

| Área | Situação | O que falta para produção |
|---|---|---|
| Sessões, terminal, anexos | ✅ Implementado; as conversas voltam depois de suspender e, com o código, quando o container ou o StatefulSet da sandbox é removido por fora ([recuperação](../operations/backup.md#recuperar-uma-sandbox-removida-por-fora)); o que se digita enquanto o terminal conecta [não se perde](07-frontend-e-temas.md#digitar-antes-de-o-terminal-abrir) | Validar com o piloto |
| Preview das portas | ✅ O dono abre no navegador as portas que o agente sobe na sandbox, pelo menu da sandbox (ADR 0010). Testado no ambiente local | Domínio de preview próprio, com DNS e certificado coringa; só então funciona no celular |
| Navegador da sandbox | ✅ O agente abre a aplicação num navegador sem tela, clica, digita, confere o console e a rede e tira prints, que só o dono vê, com prazo. No GitLab, ele publica um print no MR, e o agente também, se o gatilho e a organização deixarem ([ADR 0047](../adr/0047-print-no-mr.md)). Opcional por blueprint, com regra da organização e do time, e só sai pelo proxy ([guia](../operations/navegador.md), [ADR 0036](../adr/0036-navegador-da-sandbox.md)). Testado no Docker, em amd64 e arm64 | Testar num cluster; publicar a imagem; pôr o print no PR do GitHub, quando ele documentar uma API para isso; testar com um GitLab real |
| Editor da pessoa | 🟡 O dono abre a sandbox no editor da própria máquina, por SSH, com prazo, corte na hora e auditoria. Desligado de fábrica, com regra da organização e do time ([guia](../operations/editor.md), [ADR 0065](../adr/0065-editor-na-maquina-da-pessoa.md)). Testado com o OpenSSH | Testar com o VS Code, o Zed e os da JetBrains; programa para Windows |
| Editor no navegador | 🟡 O dono edita e commita o código da sandbox em outra aba, com a ajuda da linguagem em Go, Java, Python e TypeScript, sem terminal. Roda num ambiente à parte, sem login nem segredo, com prazo, memória própria, corte na hora e auditoria. Desligado de fábrica, com regra da organização e do time ([guia](../operations/editor-no-navegador.md), [ADR 0068](../adr/0068-editor-no-navegador.md)). Testado no Docker e num cluster kind | Testar com sandboxes em microVM (Kata); enviar os commits por um botão; Gradle |
| Compartilhar sessões | 🟡 O dono deixa pessoas ou o time verem uma sessão ao vivo, sem digitar, com prazo, presença, corte na hora e auditoria ([guia](../operations/compartilhar-sessao.md), [ADR 0021](../adr/0021-compartilhar-sessao.md)). Quem acompanha pode sugerir um texto, que só chega ao agente parado e com o aceite do dono ([ADR 0025](../adr/0025-sugerir-na-sessao.md)); com o OpenCode e os agentes sem base, só dá para copiar. O dono escolhe quem também lê as mudanças e baixa os anexos ([ADR 0042](../adr/0042-mudancas-e-anexos-no-convite.md)) e, se a organização ligar, quem usa a aplicação de uma porta, num endereço próprio que cai na hora ([ADR 0050](../adr/0050-preview-no-convite.md)). Para continuar numa sandbox própria, o dono passa adiante o branch e um resumo, e a outra pessoa aceita ([ADR 0027](../adr/0027-passar-adiante.md)). Se a organização ligar, dá também o controle do terminal por alguns minutos, e o retoma ao digitar ([ADR 0034](../adr/0034-conduzir-a-sessao.md)); se ele passa um tempo sem usar a plataforma, o controle acaba ([ADR 0055](../adr/0055-dono-ausente-e-relay-antigo.md)) | Mais de uma porta por convite; ler o estado de outros agentes |
| Gravar sessões | 🟡 Cada pessoa grava a saída do próprio terminal, com aviso contínuo a quem acompanha, e revê, baixa e apaga, mesmo depois de a sandbox sumir. Só ela abre; quem administra vê o tamanho e a data. Vem desligado, com regra da organização e do time, prazo e limites, segredos conhecidos apagados e conteúdo cifrado ([guia](../operations/gravar-sessoes.md), [ADR 0064](../adr/0064-gravar-sessoes.md)). Testado com um agente simulado | Medir o espaço e a carga com muita gente gravando; conferir com cada agente homologado de verdade |
| Recursos da sandbox | ✅ O agente sabe a memória, os processadores, o disco e se há Docker, compara com o `devcontainer.json` do repositório e, se faltar, troca sozinho por uma sandbox maior (`move_to_blueprint`), levando o workspace e a conversa. Testado na VM | Testar a troca pedida numa tarefa autônoma |
| Economia de recursos | ✅ Suspensão por ociosidade que não interrompe um comando silencioso, exclusão das suspensas esquecidas com aviso, limite de ligadas ao mesmo tempo, catálogo de tamanhos e prazos por time ([ADR 0014](../adr/0014-economia-de-recursos.md)). Tudo ajustável pelo administrador; a exclusão e os limites novos vêm desligados | Definir os tempos com o piloto; custo e orçamento |
| Login SSO e papéis | ✅ OIDC, testado com Keycloak; login próprio, Google e outros provedores configuráveis pelo administrador; grupos do provedor ligados a times ([como usar](../operations/grupos-do-login.md), ADR 0053); o provedor cria e desliga pessoas por SCIM 2.0, com o corte na hora ([como usar](../operations/contas-pelo-provedor.md), ADR 0059), e muda os times na hora pelos grupos dele (ADR 0063); segundo fator nas contas com senha, que a organização pode exigir, e exigência dele no SSO ([como usar](../operations/segundo-fator.md), ADR 0057). Grupos e SCIM testados com provedor simulado | Testar com contas Google reais e com o IdP da empresa, também o SCIM; chaves de acesso (WebAuthn) |
| Provider | 🟡 Docker (local) e Kubernetes, instalado pelo chart [publicado e assinado](../operations/versoes.md) a cada versão e testado em kind com `make kube-check`. Com microVM (Kata), Calico e Docker por sandbox, testado numa VM de um nó só | Repetir num cluster com mais de um nó |
| Blueprints | ✅ De catálogo, salvos a partir de uma sandbox, propostos pelo agente ou criados por ele para o próprio repositório (modo automático). No Kubernetes, a imagem é construída num pod descartável na microVM e guardada num registry do cluster (ADR 0009). Toda imagem é usada pelo digest, assinada pela instalação e verificada contra falhas conhecidas, com regra da organização e do time e exceções com prazo ([guia](../operations/seguranca-blueprints.md), ADR 0026). As que ninguém usa são relatadas e, se a organização quiser, apagadas ([limpeza](../operations/limpeza-de-imagens.md), ADR 0031). Cada versão pode ser testada numa sandbox descartável antes de valer, e a imagem, refeita numa data ou quando surge uma correção; o workspace de um blueprint salvo também é levado ao código novo ([guia](../operations/manutencao-dos-blueprints.md), ADRs 0030 e 0043). O teste de uma versão e a recuperação do disco do registry são provados em kind, sem microVM. Com o Kyverno, o cluster também confere a assinatura das imagens da plataforma ([guia](../operations/assinatura-no-cluster.md), ADR 0054) | Testar a verificação, o digest e a assinatura exigidos num cluster de verdade; conferir no cluster a assinatura das imagens que a instalação constrói |
| Rede | ✅ Rede interna e proxy de saída com allowlist; sandbox sem DNS no Kubernetes. Cada blueprint pode restringir os destinos, também nas sandboxes abertas, e as pessoas pedem o que falta a quem administra, para o blueprint ou para o time, com prazo ([guia](../operations/rede.md), ADRs 0029 e 0037). O proxy confere o endereço, e um nome liberado não leva à rede interna (ADR 0032). A origem da conexão foi testada com Docker e, em kind, com Calico; a lista por blueprint é provada em kind, com a rede padrão dele | Repetir o teste de origem forjada com microVM e com outros CNIs; teste de penetração |
| Conexão do `agentd` | ✅ TLS com CA própria (obrigatório no Kubernetes) e token de vida curta por sandbox, com renovação, revogação, [troca da chave](../operations/chave-dos-agentes.md) sem recriar sandboxes e aviso quando uma não guarda a credencial nova | mTLS, para quem exigir; esconder a credencial do próprio agente |
| Segredos | 🟡 OpenBao persistente num nó, com política mínima e token renovado pelo control plane. Variáveis da pessoa e do time, para todos os repositórios ou um só, com a origem de cada uma na tela e regra da organização; as tarefas de gatilhos e agendamentos só recebem as da pessoa que o dono escolher ([guia](../operations/variaveis.md), ADRs [0039](../adr/0039-variaveis-por-time-e-repositorio.md) e [0049](../adr/0049-variaveis-da-pessoa-nas-tarefas.md)) | TLS, alta disponibilidade e unseal por KMS/HSM; integração com um cofre que a empresa já usa |
| Observabilidade | ✅ Métricas do Prometheus em porta própria, prontidão, alertas, painel e registros em JSON com o número do pedido: [como ligar](../operations/observabilidade.md) | Ajustar os limites dos alertas com o piloto; rastreamento, se surgirem mais serviços |
| Alta disponibilidade | 🟡 Uma segunda réplica do control plane e uma do Relay esperam prontas e assumem se a ativa cair, travar ou ficar sem rede, sem nunca haver duas trabalhando, também quando o nó cai com as duas ativas; opção do chart, desligada de fábrica e ensaiada em kind com dois nós (`make kube-standby-check`): [guia](../operations/alta-disponibilidade.md), [ADR 0058](../adr/0058-reserva-do-control-plane.md) e [0062](../adr/0062-reserva-do-relay.md) | Ensaiar num cluster de verdade, com a queda de um nó |
| Backup | ✅ Banco e segredos num pacote cifrado, com restauração testada em outra instalação a cada mudança (`make backup-check`): [backup](../operations/backup.md) | Agendar e testar todo mês na instalação de verdade; backup contínuo do banco |
| GitLab | 🟡 Cada pessoa conecta quantas contas usar, por OAuth ou com token pessoal, e a plataforma escolhe a do repositório ([guia](../operations/conectar-por-oauth.md), ADR 0044). Testado com servidor simulado | Testar o OAuth e um projeto com contas reais |
| GitHub | 🟡 Várias contas como no GitLab, por GitHub App ou com token pessoal: clone, push e PR draft, testado com servidor simulado ([guia](../operations/conectar-por-oauth.md), ADR 0044) | Testar o App com contas reais, repositório real e Enterprise Server |
| Repositórios liberados | ✅ A organização, o time e a conta de código dizem em quais repositórios os agentes trabalham, com busca nos formulários ([como usar](../operations/repositorios.md), ADR 0017). Testado com servidor simulado | Testar a busca com GitLab e GitHub reais |
| Contas de código do time | ✅ Um robô que os membros usam nas sandboxes, nos gatilhos e nos agendamentos do time sem ver o token, com token colado ou pelo GitHub App instalado, com acesso de uma hora a um repositório por vez ([guia](../operations/robo-por-github-app.md), ADR 0052), com lista própria, corte ao sair do time e o nome de quem pediu no MR; o robô age, mas não comanda o agente ([como usar](../operations/contas-de-time.md), ADR 0022). Testado com servidor simulado | Testar com GitLab e GitHub reais, também o App instalado; receber o webhook do App |
| Agentes autônomos | 🟡 Issue → MR ou PR → conversa pelos comentários, no GitLab e no GitHub, acionado pelo dono do gatilho e por quem ele liberar, com instruções próprias por gatilho; alertas do Grafana, do Datadog e de qualquer ferramenta com webhook; tarefas agendadas; o cartão no GitHub Projects ou no quadro do GitLab aciona a tarefa e anda sozinho até a conclusão ([guia](../operations/trabalhar-pelo-quadro.md)); um agente revisa MRs e PRs e comenta, sem poder publicar código ([guia](../operations/revisor-de-codigo.md), ADR 0035); o agente corrige o CI que falhou no MR ou PR da própria tarefa, com limite de tentativas ([guia](../operations/correcao-do-ci.md), ADR 0040); o que espera uma vaga ou a verba aparece numa fila, com ordem justa entre os gatilhos, prazo e conferência da issue antes de começar ([guia](../operations/tarefas-em-espera.md), ADR 0046). O revisor foi testado com GitLab e GitHub reais, por token | Testar com Grafana e Datadog reais, o quadro e a correção do CI com os dois servidores reais, e o revisor com o GitHub App |
| Tarefas divididas | ✅ A pessoa divide uma tarefa em partes, ou confirma a divisão que um agente propôs; cada parte tem agente, sandbox e branch, e uma etapa final junta tudo num MR ou PR. Uma parte que falha não derruba as outras ([guia](../operations/tarefas-divididas.md), [ADR 0066](../adr/0066-tarefas-divididas.md)). Testado com servidor e agente simulados | Usar com agentes e repositórios reais; partes em repositórios diferentes ou que dependem de outra |
| Conta do login dos agentes | ✅ Antes de cada sandbox ligar, a plataforma confere de que conta é o login e, se mudou, espera a pessoa dizer se foi ela; tarefas e revisões terminam com aviso. Regra da organização, ligada de fábrica ([guia](../operations/login-dos-agentes.md), [ADR 0067](../adr/0067-conta-do-login-dos-agentes.md)). Testado no Docker, com um login simulado | Testar num cluster e com contas reais; conferir o token com o provedor, se um deles documentar como; ler a conta de agentes cadastrados |
| Políticas de segurança | ✅ A organização e cada time decidem em quais branches os agentes não publicam, as opções de push, Docker, preview, navegador do agente, variáveis de time e as da pessoa nas tarefas, com a origem de cada regra em **Configurações → Segurança** e a auditoria do que afrouxou; dois perfis prontos e as regras num arquivo, com a comparação antes de aplicar ([como usar](../operations/politicas-de-seguranca.md), ADRs 0023 e 0041). Testado com servidores simulados | A política de um time por arquivo; testar com GitLab e GitHub reais |
| Login no navegador | ✅ A organização escolhe a validade e o tempo sem uso, com aviso antes e volta à mesma sessão; cada pessoa vê onde está conectada e sai de lá, e a administração encerra os logins de alguém ([como usar](../operations/login.md), ADR 0045) | Ser avisada quando a pessoa sai do provedor |
| Identificação no git | ✅ Commits, MRs, PRs e comentários dizem qual agente os fez e se foi sozinho, com o que o acionou e quem autorizou; todo push vai para a auditoria com branches, commits e modo ([guia](../operations/autoria-no-git.md), ADR 0019). GitLab e GitHub testados com servidores simulados | Conferir com repositórios reais |
| Webhooks de saída | ✅ Eventos de tarefas, sandboxes, sessões e pedidos de revisão enviados a um programa da pessoa ou do time, assinados, com novas tentativas e histórico | Ver o uso com integrações reais |
| API | ✅ Tokens pessoais com escopos e validade, e especificação OpenAPI: [tokens](../development/api-tokens.md) | Ver o uso com scripts e CI reais |
| Memória dos agentes | ✅ Por pessoa, geral e por repositório, editável na interface | Ver o uso com agente real; memória de time |
| Perfis e skills | ✅ Instruções e skills da organização, do time e da pessoa, com versões, importação e regras, entregues a qualquer agente ([uso](../operations/perfis-e-skills.md)); playbooks, os pedidos prontos com campos, para sandboxes, sessões, gatilhos e agendamentos ([uso](../operations/playbooks.md), ADR 0048); leitura conferida com o Claude Code 2.1.352 e o OpenCode 2.6.6 | Importar de um repositório, com aprovação |
| Servidores MCP | ✅ Servidores remotos por HTTPS da organização, do time e da pessoa, atendidos pela plataforma, que não entrega a credencial à sandbox. Com teste, ferramentas permitidas, opção para as tarefas sem ninguém por perto e auditoria do uso. Com credencial fixa ou com o login de cada pessoa por OAuth, renovado e revogado pela plataforma ([guia](../operations/servidores-mcp.md), ADRs [0051](../adr/0051-servidores-mcp-pela-plataforma.md) e [0061](../adr/0061-login-de-cada-pessoa-nos-servidores-mcp.md)). Testado com servidores simulados | Testar com servidores e provedores de login reais |
| Alertas | ✅ A sessão avisa quando pede permissão, pergunta, falha ou termina; testado com o Claude Code 2.1.352 e um modelo simulado. Com a plataforma fechada, o aviso vai para o espaço do Google Chat da pessoa (link da sessão, MR ou PR aberto, tarefa autônoma que falhou). Pelo Slack ou pelo Google Chat, a pessoa também responde ao agente num fio da mensagem direta, se a organização permitir; testado com serviços simulados ([guia](../operations/conversa-pelo-chat.md), [ADR 0060](../adr/0060-conversa-pelo-chat.md)) | Slack e Google Chat de verdade; Teams |
| Temas | ✅ Cores, cantos e nome do produto | Logo, favicon e fontes no pacote; tema por time |
| Auditoria | 🟡 Registro e consulta na interface; exportação em CSV e JSON Lines, entrega contínua pelos webhooks da organização e prazo para auditoria, tarefas, revisões e registros de execução ([guia](../operations/auditoria.md), [ADR 0038](../adr/0038-auditoria-para-fora.md)) | Validar com um SIEM de verdade |
| Painel de uso | ✅ Pessoas ativas, sessões, tarefas, tempo ligada e recursos reservados, por pessoa, time e organização, em totais que não dizem de quem é o uso, com CSV e API ([guia](../operations/uso.md), ADR 0024). Com um preço da organização, o custo estimado do que foi reservado, também por sandbox ([guia](../operations/orcamento.md), ADR 0028) | Conferir os números com o piloto |
| Quotas | 🟡 Limite de sandboxes por usuário (`CP_MAX_SANDBOXES_PER_USER`, padrão 5) e CPU, memória e disco por blueprint ou por tamanho do catálogo; limite de ligadas ao mesmo tempo por pessoa; limite de ligadas por time e orçamento mensal, que avisa em 80% e 100% e, se a organização quiser, impede novas sandboxes sem desligar nada ([guia](../operations/orcamento.md), [ADR 0033](../adr/0033-quota-e-bloqueio-por-time.md)) | Disco no Docker local |

## Próximas entregas

Na ordem prevista, que pode mudar. O que já entrou está na tabela acima e no [CHANGELOG](../../CHANGELOG.md); quem entrega um item o tira daqui.

- Conversar com a sessão pelo Microsoft Teams.

**Adiado:** Jira e Linear como origem de tarefas, interface em inglês e site de documentação.

## Princípio do MVP

O MVP precisa provar **uma** coisa: *um dev consegue trabalhar com o Claude Code num ambiente remoto, só pelo navegador, e entregar o resultado como MR, sem colocar a rede da empresa em risco.*

Tudo que não serve a essa prova fica para depois. A interface de infraestrutura (`provider.Provider`) e a de clients (`adapter.Adapter`) já existem no código.

## Escopo do MVP

### Dentro

| Área | O que entra |
|---|---|
| Acesso | Login via SSO corporativo (OIDC). Papéis `admin`, `auditor` e `dev`, e times com `maintainer` e `member` (ADR 0011) |
| Sessões | Criar, listar, abrir, encerrar. Várias por usuário. Suspensão por ociosidade e retomada |
| Ambiente | **Um provider** (`K8sSandboxProvider`), **Linux**, **um ou dois blueprints** construídos no CI, com **blueprint configurado** (repos + setup salvos em snapshot, estilo Devin) |
| Sessões por sandbox | Várias sessões (tmux) por sandbox, com visão geral de status e preview |
| Client | **Claude Code** em modo interativo, login do usuário dentro da sessão |
| Terminal | Terminal web (xterm.js) via Relay, sobrevivendo à desconexão (tmux) |
| Workspace | PVC persistente para `/workspace`, `~/.agent-home` (configuração) e `~/.agent-login` (login do usuário) |
| Git | **GitLab** (primeiro SCM; testes em gitlab.com): clone com token de curta duração e criação de MR draft |
| Contexto | `CLAUDE.md` da empresa injetado na sessão (uma camada só) |
| Secrets | Variáveis de ambiente por projeto, guardadas no OpenBao |
| Segurança | Namespace/cluster isolado, NetworkPolicy default-deny, Egress Proxy com allowlist, bloqueio de metadados, `agentd` com token de vida curta, log de auditoria básico |
| UI | Lista de sessões, tela de sessão (terminal + status), nova sessão, secrets. Tudo validado com impeccable |

### Fora (fica para as próximas fases)

- Windows e macOS.
- Outros clients.
- Webhooks e Trigger Engine.
- Modo tarefa headless.
- Timeline estruturada, diff e preview na UI.
- Platform MCP.
- Temas instaláveis (mas a regra de tokens, sem valores fixos, vale desde o primeiro componente).
- Warm pools, pipeline completo de blueprints com scan e assinatura.
- IDE no navegador e túnel para IDE local.
- Credential Injector no proxy (no MVP, o token git de curta duração entra na sandbox).

### Critérios de sucesso do piloto

- Um grupo piloto de devs consegue fazer tarefas reais e abrir MRs **sem usar ambiente local**.
- Sessão pronta para uso em tempo aceitável para o piloto (medir e definir a meta depois do spike).
- Nenhum acesso da sandbox à rede corporativa, comprovado por teste de penetração interno.
- Nenhum trabalho perdido ao suspender e retomar.

## Fases

```mermaid
flowchart LR
    f0[Fase 0<br/>Esqueleto] --> f1[Fase 1<br/>MVP piloto]
    f1 --> f2[Fase 2<br/>Automação]
    f2 --> f3[Fase 3<br/>Multi-client e Windows]
    f3 --> f4[Fase 4<br/>macOS e escala]
```

### Fase 0 — Esqueleto funcional

Objetivo: validar o caminho crítico de ponta a ponta, sem segurança nem persistência.

1. `agentd` mínimo: conecta ao Relay e abre um PTY com `tmux`.
2. Relay: liga um WebSocket do navegador ao PTY do `agentd`.
3. UI mínima com xterm.js.
4. Tudo num cluster local (kind ou k3d), sandbox como pod comum.

Resultado: abrir o Claude Code num pod pelo navegador.

### Fase 1 — MVP piloto

O escopo descrito acima. Ordem sugerida:

1. API e Session Service (máquina de estados, Postgres).
2. `K8sSandboxProvider` com agent-sandbox e RuntimeClass de isolamento.
3. PVCs, suspensão e retomada, push de branch WIP.
4. SSO, RBAC mínimo, token de vida curta do `agentd`.
5. Segmentação de rede e Egress Proxy.
6. Conector GitLab/GitHub com token de curta duração e MR draft.
7. Secrets via OpenBao; `CLAUDE.md` da empresa.
8. UI completa do escopo, validada com impeccable.

### Fase 2 — Automação (agentes autônomos)

Objetivo explícito do produto: além do uso interativo, os agentes trabalham de forma **autônoma**, disparados por eventos externos. Criam o código e abrem o MR; o dev valida e responde **no próprio MR**, e o agente continua a partir do comentário.

- ✅ Webhooks, Trigger Engine e tarefas autônomas.
- ✅ Retomada da sessão por comentário na issue ou no MR.
- ✅ Platform MCP: MR ou PR, issue e cartões, blueprints, memória, troca de sandbox, andamento, perguntas à pessoa, pedido de variáveis e endereços de preview (lista em [05](05-adaptadores-e-contexto.md)).
- ✅ Timeline estruturada e diff na UI (painel "Mudanças": o que o agente fez, commits e arquivos, com o diff de cada um).
- ✅ Token git fora da sandbox: o push passa pela plataforma, que injeta a credencial.
- ✅ Warm pools por gatilho: reservas clonadas, preparadas e desligadas que as tarefas pegam prontas ([02](02-componentes.md)).
- ✅ Pipeline de blueprints com verificação e assinatura.
- ✅ Temas instaláveis.

### Fase 3 — Multi-client e Windows

- ✅ Segundo adaptador de client (valida a abstração): OpenCode com Platform MCP e instruções; agente escolhido na sessão entre os homologados pelo administrador, com os destinos de cada um na allowlist. Pergunta e pedido de variável viram alerta pelas chamadas ao Platform MCP, em qualquer agente. O administrador cadastra agentes novos, inclusive launchers "baseados em" um agente conhecido. Cada agente cadastrado é instalado numa imagem própria, montada só para leitura nas sandboxes novas. Um client com login próprio tem uma entrada de login na Nova sessão e uma pasta de estado que vale em todas as sandboxes da pessoa. Dois agentes com o mesmo comando convivem, cada um com a sua instalação e o seu login, e um cadastro pode ser duplicado. Gatilhos e tarefas agendadas escolhem o agente que executa as tarefas; o Claude Code e os launchers dele retomam a conversa pelo id, e os demais recomeçam com o contexto da tarefa. O agente também escolhe o agente das sessões que abre pelo Platform MCP. O control plane e o `agentd` perguntam ao adaptador de cada agente (`internal/adapter`) em vez de conferir se é o Claude Code. O Claude Code e o OpenCode também saíram da imagem base: cada um vem numa imagem própria, montada como a dos cadastrados.
- ✅ Contexto em camadas: instruções e skills da organização, do time e da pessoa, além das do repositório e da tarefa.
- `KubeVirtProvider` e blueprints Windows.
- IDE no navegador.
- ✅ Preview das portas (adiantado: ADR 0010).

### Fase 4 — Canais de interação (chat)

- ✅ Conversar com uma sessão pelo Slack e pelo Google Chat (ADR 0060). Falta o Teams, e aprovar ações pelo chat fica de fora por segurança. Os avisos de saída ("o agente precisa de você", "MR aberto", "tarefa falhou") já chegam por webhook do Google Chat (Configurações → Avisos).
- Mesmo modelo dos webhooks: o chat é mais um canal de entrada e saída do Trigger Engine e do Platform MCP (`ask_human` responde por onde o dev estiver).

### Fase 5 — macOS e escala

- `OrchardProvider` e blueprints macOS.
- Túnel para IDE local.
- Quotas, relatórios de custo, alta disponibilidade.
- Avaliar licença global (se fizer sentido).

## Spikes pendentes 🔬

| Spike | Pergunta a responder | Antes da |
|---|---|---|
| Isolamento nos nós disponíveis | Os nós suportam Kata (virtualização)? Se não, gVisor serve para o piloto? | Fase 1 |
| agent-sandbox | Maturidade do projeto; warm pool e PVC funcionam como esperado? | Fase 1 |
| Claude Code headless e hooks | Flags, formato do stream JSON, hooks disponíveis na versão atual | Fase 2 |
| Credential Injector | Injetar token git no proxy funciona com HTTPS e com os clients? | Fase 2 |
| KubeVirt + Windows | Tempo de boot, licenciamento, imagem | Fase 3 |
| Tart/Orchard | Licença para uso comercial interno, operação | Fase 4 |
| Licenças de LLM | Confirmação jurídica do modelo de credenciais | Fase 1 |
