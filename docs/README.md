# Documentação — Remote Agents

Plataforma para provisionar ambientes remotos (VMs e pods) e operar **clients de agentes de código existentes** (começando pelo Claude Code CLI) por uma interface web, sem que o desenvolvedor precise ter o ambiente de desenvolvimento na própria máquina.

> Status (2026-12-19): estes documentos descrevem a **arquitetura-alvo**. O que já está implementado, e onde a implementação local difere do alvo, está em [Situação atual](architecture/09-roadmap.md#situação-atual). Itens marcados com 🔬 precisam de spike antes de virar decisão definitiva.

## Arquitetura

| Documento | Conteúdo |
|---|---|
| [01 — Visão geral](architecture/01-visao-geral.md) | Objetivos, requisitos, não-objetivos, contexto e glossário |
| [02 — Componentes](architecture/02-componentes.md) | Zonas de rede, control plane, `agentd`, providers, dados |
| [03 — Fluxos](architecture/03-fluxos.md) | Sessão interativa, webhook → MR, revisão, ciclo de vida |
| [04 — Segurança](architecture/04-seguranca.md) | Modelo de ameaças, controles, credenciais e licenças |
| [05 — Adaptadores e contexto](architecture/05-adaptadores-e-contexto.md) | Suporte a vários clients e injeção de contexto da plataforma |
| [06 — Blueprints](architecture/06-blueprints.md) | Imagens base dos ambientes, build e warm pools |
| [07 — Frontend e temas](architecture/07-frontend-e-temas.md) | Stack de UI, temas instaláveis, validação com impeccable |
| [08 — Implantação](architecture/08-implantacao.md) | Clusters, rede, stack de infraestrutura, observabilidade |
| [09 — Roadmap](architecture/09-roadmap.md) | Fases do MVP e spikes pendentes |

## Operação

| Documento | Conteúdo |
|---|---|
| [Versões](operations/versoes.md) | Instalar, conferir a assinatura, atualizar, voltar atrás e lançar uma versão |
| [Alta disponibilidade](operations/alta-disponibilidade.md) | As réplicas de reserva do control plane e do Relay: ligar, o que cobre e o que não cobre |
| [Observabilidade](operations/observabilidade.md) | Prontidão, métricas do Prometheus, alertas, painel e registros |
| [Perfis e skills](operations/perfis-e-skills.md) | Instruções e skills da organização, do time e de cada pessoa: exemplo completo, regras e importação |
| [Playbooks](operations/playbooks.md) | Pedidos prontos com campos a preencher: criar, usar numa sandbox ou sessão e prender a um gatilho ou agendamento |
| [Servidores MCP](operations/servidores-mcp.md) | Ferramentas de fora para os agentes, sem entregar a credencial à sandbox: cadastrar, testar, regras e servidores internos |
| [Repositórios liberados](operations/repositorios.md) | Limitar os repositórios em que os agentes trabalham, na organização, no time e na conta |
| [Conectar contas de código sem colar token](operations/conectar-por-oauth.md) | Cadastrar a aplicação do GitLab e o GitHub App, as permissões de cada um, quando a conta pede para conectar de novo e como exigir |
| [Contas de código do time](operations/contas-de-time.md) | Criar um robô para o time, limitar os repositórios dele, trocar o token e o que acontece quando alguém sai |
| [Robô do time por GitHub App](operations/robo-por-github-app.md) | Usar o App instalado no lugar de um token: a chave, a prova de quem administra, o que muda no GitHub e quando a conta para |
| [Variáveis de ambiente](operations/variaveis.md) | Guardar segredos seus ou do time, para todos os repositórios ou um só: quem recebe, qual vence, quando vale e o que fazer quando alguém sai |
| [Trabalhar pelo quadro](operations/trabalhar-pelo-quadro.md) | Acionar e acompanhar o agente pelos quadros do GitLab e do GitHub: passo a passo, quem comanda e o que fazer quando o cartão não anda |
| [Acesso das sandboxes e troca da chave](operations/chave-dos-agentes.md) | Prazo do token das sandboxes, trocar a `AGENT_KEY` sem parar ninguém e o que fazer quando uma perde o acesso |
| [Políticas de segurança](operations/politicas-de-seguranca.md) | Branches protegidos, opções de push, Docker, preview, navegador e variáveis de time, por organização e time, e o que o token precisa |
| [Grupos do login e times](operations/grupos-do-login.md) | Que grupo do provedor de login dá que time, o que acontece a cada login ou na hora, por SCIM, e quando os grupos não vêm |
| [Segundo fator](operations/segundo-fator.md) | Ligar o seu, exigir de todos ou do SSO, e o que fazer quando alguém perde o celular |
| [Contas pelo provedor (SCIM)](operations/contas-pelo-provedor.md) | O provedor de login avisa quem entrou, mudou ou saiu, também dos grupos: ligar, trocar o token, o que ele alcança, o freio e o que fazer depois de restaurar um backup |
| [Login no navegador](operations/login.md) | Validade e tempo sem uso, onde cada um está conectado, encerrar os logins de alguém e o que sair faz no provedor |
| [Rede](operations/rede.md) | A que destinos da internet as sandboxes chegam: a lista da organização, a de cada blueprint, os destinos de cada time, os pedidos e o que o cluster precisa garantir |
| [Navegador da sandbox](operations/navegador.md) | O agente abre a aplicação, testa e tira prints: oferecer a imagem, ligar no blueprint, quem vê, publicar no MR e o que fica de fora |
| [Editor na sua máquina](operations/editor.md) | Abrir a sandbox no VS Code, no Zed ou por SSH, cortar o acesso, o que liberar na rede e o que muda na máquina |
| [Editor no navegador](operations/editor-no-navegador.md) | Editar e commitar o código da sandbox em outra aba, sem terminal: ligar, o que a instalação precisa, quando ele acaba, memória e segurança |
| [Revisor de código](operations/revisor-de-codigo.md) | Pôr um agente para comentar MRs e PRs: ligar, pedir uma revisão, forks, limites e o que ele não garante |
| [Correção do CI](operations/correcao-do-ci.md) | O agente corrige o CI que falhou no próprio MR ou PR: ligar, permissões do token, tentativas e quando ele para |
| [Tarefas em espera](operations/tarefas-em-espera.md) | Por que uma tarefa espera, quem começa primeiro, o que é conferido, como tirar da fila e o prazo |
| [Tarefas divididas](operations/tarefas-divididas.md) | Dividir uma tarefa entre agentes paralelos: criar ou confirmar, acompanhar, o que fazer quando uma parte falha e como tudo vira um MR |
| [Identificação do agente no git](operations/autoria-no-git.md) | O que aparece em commits, MRs e comentários, como ligar e desligar, e até onde confiar |
| [Painel de uso](operations/uso.md) | Pessoas, sessões, tarefas, tempo e recursos por período: quem vê o quê, o que cada número conta e como exportar |
| [Compartilhar uma sessão](operations/compartilhar-sessao.md) | Deixar alguém ver uma sessão ao vivo, mostrar as mudanças e os anexos, sugerir textos ao agente, digitar por alguns minutos ou continuar o trabalho numa sandbox própria: convidar, aceitar, parar, o que a pessoa vê e as regras |
| [Login dos agentes](operations/login-dos-agentes.md) | O que fazer quando a plataforma pergunta se foi você que trocou de conta, o que acontece com as tarefas e o que a conferência não impede |
| [Gravar sessões](operations/gravar-sessoes.md) | Gravar o terminal, rever, baixar e apagar: o que entra, o que a limpeza de segredos não pega, os limites, o prazo e o que quem administra vê |
| [Conversar pelo chat](operations/conversa-pelo-chat.md) | Responder ao agente pelo Slack ou pelo Google Chat: ligar o canal e a conta, a regra do conteúdo, quando a mensagem não chega e o que ainda não foi provado |
| [Auditoria e retenção](operations/auditoria.md) | Exportar a auditoria, entregá-la a um SIEM, o formato dos registros e por quanto tempo cada um fica guardado |
| [Preço e orçamento](operations/orcamento.md) | Dar preço ao recurso reservado, a verba mensal de cada time e os avisos |
| [Segurança dos blueprints](operations/seguranca-blueprints.md) | Falhas das imagens, exceções, base de falhas com e sem internet, assinatura e digest exigido no cluster |
| [Assinatura no cluster](operations/assinatura-no-cluster.md) | O cluster recusar imagens sem a assinatura esperada: ligar com o Kyverno, espelho interno, sem internet e o que acontece se ele cair |
| [Manutenção dos blueprints](operations/manutencao-dos-blueprints.md) | Testar cada versão antes de ela valer e refazer a imagem sozinha: comandos, conta usada e o que fazer quando falha ou para |
| [Limpeza das imagens](operations/limpeza-de-imagens.md) | Relatar e apagar as imagens que ninguém usa e recuperar o disco do registry |
| [Backup e restauração](operations/backup.md) | O que copiar, o que guardar à parte, agendar, restaurar no Compose e no Kubernetes |

## Desenvolvimento

| Documento | Conteúdo |
|---|---|
| [Ambiente local](development/ambiente-local.md) | Ferramentas, Docker Compose, usuários de teste, GitLab, GitHub e automação |
| [Testes e2e](development/testes-e2e.md) | `make e2e`: rodar, investigar uma falha, escrever um cenário e o isolamento |
| [Testes instáveis](development/testes-instaveis.md) | Achar os testes que variam, corrigir sem afrouxar e o que o CI recusa |
| [Organização do código](development/organizacao-do-codigo.md) | Pacotes, regras de dependência, testes e onde acrescentar cada coisa |
| [API REST](development/api-rest.md) | Paginação, filtros, ordenação, expansão, erros e todas as rotas |
| [Tokens de API](development/api-tokens.md) | Usar a API num script, com `curl` do começo ao fim, e os escopos |
| [Webhooks](development/webhooks.md) | Receber os eventos da plataforma num programa seu: eventos, assinatura, falhas e destinos internos |

## Decisões (ADRs)

| ADR | Decisão | Status |
|---|---|---|
| [0001](adr/0001-construir-produto-sobre-primitivas.md) | Construir o produto sobre primitivas prontas, não sobre uma plataforma pronta | Proposto |
| [0002](adr/0002-agentd-com-conexao-de-saida.md) | `agentd` na sandbox com conexão apenas de saída via Relay | Proposto |
| [0003](adr/0003-isolamento-de-execucao.md) | Isolamento com Kata (Linux), KubeVirt (Windows) e Orchard (macOS) | Proposto |
| [0004](adr/0004-credenciais-e-licencas.md) | Credenciais de curta duração e licença do próprio usuário | Proposto |
| [0005](adr/0005-stack-go-e-react.md) | Go no backend e no `agentd`, React + TypeScript no frontend | Proposto |
| [0006](adr/0006-frontend-shadcn-ui.md) | shadcn/ui (Base UI + Tailwind v4) e validação com impeccable | Aceito |
| [0007](adr/0007-temas-como-dados.md) | Temas instaláveis em tempo de execução, apenas como dados | Aceito |
| [0008](adr/0008-docker-dentro-da-microvm.md) | Docker da sandbox dentro da microVM dela | Aceito |
| [0009](adr/0009-registry-do-cluster-para-blueprints.md) | Registry do cluster para as imagens dos blueprints, construídas num pod descartável na microVM |
| [0010](adr/0010-preview-de-portas-da-sandbox.md) | Preview das portas da sandbox: um endereço por sandbox e porta, pelo Relay, só para o dono |
| [0015](adr/0015-webhooks-de-saida.md) | Webhooks de saída: fila no banco, assinatura no Standard Webhooks e destino conferido na conexão | Aceito |
| [0016](adr/0016-perfis-e-skills.md) | Perfis e skills em três níveis, entregues pela plataforma em pastas só dela | Aceito |
| [0017](adr/0017-repositorios-permitidos.md) | Repositórios permitidos em três listas, da organização, do time e da conta, com uma decisão só | Aceito |
| [0018](adr/0018-trabalhar-pelo-quadro.md) | O cartão no quadro do git aciona o agente, e a plataforma o move pelas etapas da tarefa | Aceito |
| [0019](adr/0019-autoria-do-agente-no-git.md) | O git diz o que o agente fez, sozinho ou com a pessoa: linhas no commit, rodapé do servidor e push na auditoria | Aceito |
| [0020](adr/0020-acesso-do-agentd.md) | Acesso do `agentd` com token de vida curta, credencial trocada a cada uso e duas chaves durante a troca | Aceito |
| [0021](adr/0021-compartilhar-sessao.md) | Compartilhar uma sessão em níveis, a começar por só ver: convite com prazo, rota própria e corte na hora | Aceito |
| [0022](adr/0022-contas-de-codigo-do-time.md) | Contas de código do time, com um robô compartilhado, lista fechada e a conta pessoal na frente | Aceito |
| [0023](adr/0023-politicas-de-seguranca.md) | Regras de segurança da organização, que o time só restringe, com origem, conflito e auditoria do que afrouxou | Aceito |
| [0024](adr/0024-medir-o-uso.md) | Uso medido em trechos gravados junto com cada mudança, só em totais, sem dizer de quem | Aceito |
| [0025](adr/0025-sugerir-na-sessao.md) | Sugerir numa sessão compartilhada: o texto só chega ao agente parado, com o aceite do dono | Aceito |
| [0026](adr/0026-verificacao-e-assinatura-das-imagens.md) | Imagens usadas pelo digest, assinadas pela instalação e verificadas, com regra, exceção com prazo e origem da falha | Aceito |
| [0027](adr/0027-passar-adiante.md) | Passar o trabalho adiante pelo branch e por um resumo: as duas pessoas aceitam, e nada do disco muda de mão | Aceito |
| [0028](adr/0028-custo-do-recurso-reservado.md) | Custo é o recurso reservado vezes um preço da organização; o orçamento do time só avisa | Aceito |
| [0029](adr/0029-rede-por-blueprint.md) | Rede por blueprint: a lista só reduz, a sandbox é reconhecida pelo IP de origem, e ampliar pede aprovação | Aceito |
| [0030](adr/0030-manutencao-dos-blueprints.md) | Cada versão de blueprint é testada numa sandbox descartável, com a conta de uma pessoa que escolheu emprestá-la | Aceito |
| [0031](adr/0031-limpeza-das-imagens.md) | Limpeza das imagens sem uso: relatar antes de apagar, e parar o registry para recuperar o disco | Aceito |
| [0032](adr/0032-endereco-dos-destinos-liberados.md) | O proxy de saída confere o endereço do destino, e o nome exato vale mais que o curinga | Aceito |
| [0033](adr/0033-quota-e-bloqueio-por-time.md) | Limite de ligadas por time e orçamento que impede novas sandboxes, opcionais; nada ligado é desligado | Aceito |
| [0034](adr/0034-conduzir-a-sessao.md) | Conduzir a sessão de outra pessoa: desligado de fábrica, por pouco tempo, uma pessoa por vez e com o dono presente | Aceito |
| [0035](adr/0035-revisor-de-codigo.md) | O revisor de código lê numa sandbox sem poder publicar, e a plataforma comenta por ele | Aceito |
| [0036](adr/0036-navegador-da-sandbox.md) | Navegador sem tela na sandbox, conduzido pelo agente: opcional, só pelo proxy, com prints só do dono | Aceito |
| [0037](adr/0037-rede-por-time.md) | Rede por time: o destino segue a sandbox, e o nome completo se pede pela recusa | Aceito |
| [0038](adr/0038-auditoria-para-fora.md) | A auditoria sai por arquivo e pelos webhooks, no mesmo formato, e os registros ganham prazo; sem encadeamento por hash | Aceito |
| [0040](adr/0040-correcao-do-ci.md) | O agente corrige o CI do próprio MR, com tentativas contadas, e o pipeline é conferido por fora | Aceito |
| [0041](adr/0041-politica-por-arquivo.md) | Perfis de segurança e política por arquivo: comparar antes, aplicar tudo ou nada, e só o que muda | Aceito |
| [0042](adr/0042-mudancas-e-anexos-no-convite.md) | Mudanças e anexos numa sessão compartilhada: uma permissão para cada, só leitura, e o corte interrompe o que já começou | Aceito |
| [0043](adr/0043-atualizar-o-workspace-salvo.md) | O workspace de um blueprint salvo é atualizado numa cópia, que só vale depois do teste | Aceito |
| [0044](adr/0044-conectar-contas-por-oauth.md) | Conectar contas de código por OAuth do GitLab e GitHub App: a mesma conta, com acesso curto e renovação de uso único | Aceito |
| [0045](adr/0045-login-no-navegador.md) | Login no navegador: prazos da organização, só a pessoa conta como uso, e o mínimo sobre o dispositivo | Aceito |
| [0046](adr/0046-tarefas-em-espera.md) | Quem espera na fila é conferido na hora de começar, e a vaga alterna entre os gatilhos | Aceito |
| [0047](adr/0047-print-no-mr.md) | O print no MR: o dono vê antes, e o agente só com o gatilho e a regra ligados; no GitHub ainda não dá | Aceito |
| [0048](adr/0048-playbooks.md) | Playbooks: pedidos prontos nos perfis, texto final conferido antes de enviar e versão fixa na automação | Aceito |
| [0050](adr/0050-preview-no-convite.md) | Preview numa sessão compartilhada: um endereço por pessoa e porta, com corte na hora, e cookies que um vizinho não planta | Aceito |
| [0051](adr/0051-servidores-mcp-pela-plataforma.md) | Servidores MCP do cadastro, atendidos pela plataforma: a credencial fora da sandbox e tudo conferido a cada pedido | Aceito |
| [0052](adr/0052-robo-por-github-app.md) | O GitHub App instalado como robô do time: um token por repositório e operação, e a prova de quem administra | Aceito |
| [0053](adr/0053-grupos-do-login-ligados-a-times.md) | Grupos do provedor de login ligados a times: valem a cada login, só mexem em quem colocaram, e a falta do campo não tira ninguém | Aceito |
| [0054](adr/0054-assinatura-conferida-no-cluster.md) | O cluster confere a assinatura das imagens com o Kyverno que ele já tem, recusa o que não conhece e não prende o que já roda | Aceito |
| [0055](adr/0055-dono-ausente-e-relay-antigo.md) | Quem conduz uma sessão, com o dono ausente ou o Relay de versão anterior: o uso da interface como presença, e o corte no servidor | Aceito |
| [0056](adr/0056-aproveitar-a-aprovacao-do-ci.md) | A versão aproveita o CI que já aprovou o mesmo commit | Aceito |
| [0057](adr/0057-segundo-fator.md) | Segundo fator nas contas com senha: códigos por tempo, um login à espera que não é login, e a prova do provedor no SSO | Aceito |
| [0058](adr/0058-reserva-do-control-plane.md) | Uma réplica ativa e uma de reserva no control plane: a vez com prazo no Postgres, e quem a perde não fala com mais ninguém | Aceito |
| [0059](adr/0059-contas-pelo-provedor.md) | Contas criadas e desligadas pelo provedor, por SCIM: o login prova de quem é a conta, o bloqueio tem dois donos, e um freio segura o engano | Aceito |
| [0060](adr/0060-conversa-pelo-chat.md) | Conversar com a sessão pelo chat: só mensagem direta, a conta ligada por código, o texto pelo caminho das sugestões e o conteúdo fechado de fábrica | Aceito |
| [0061](adr/0061-login-de-cada-pessoa-nos-servidores-mcp.md) | Login de cada pessoa nos servidores MCP: o token na plataforma, o endereço de login aprovado e só o dono | Aceito |
| [0062](adr/0062-reserva-do-relay.md) | Um Relay de reserva: a vez pelo control plane, o tráfego levado por ele, e os acessos cortados entregues junto | Aceito |
| [0063](adr/0063-grupos-por-scim.md) | Grupos por SCIM: uma origem só por provedor, a ligação ao grupo escolhido e não ao nome, e um freio para o grupo esvaziado por engano | Aceito |
| [0064](adr/0064-gravar-sessoes.md) | Gravar sessões: só a saída, com aviso a quem acompanha, cifrada no Postgres, e só quem gravou abre | Aceito |
| [0065](adr/0065-editor-na-maquina-da-pessoa.md) | Editor na máquina da pessoa por SSH, sem porta na sandbox: código de uso único, acesso que acaba com o login e desligado de fábrica | Aceito |
| [0066](adr/0066-tarefas-divididas.md) | Tarefa dividida entre agentes: a pessoa confirma, cada parte tem sandbox e branch, e uma etapa final junta tudo num MR | Aceito |
| [0067](adr/0067-conta-do-login-dos-agentes.md) | Conferir a conta do login do agente antes de cada sandbox ligar, e perguntar à pessoa se mudou | Aceito |

Modelo de ADR: [adr/template.md](adr/template.md).
