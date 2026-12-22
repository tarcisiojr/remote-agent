# 0020 — Acesso do `agentd` de vida curta

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

O `agentd` se identificava no Relay com um token de 30 dias, posto no ambiente do container na criação. Suspender e retomar reaproveita o container, e o ambiente de um container não muda: passados os 30 dias, a sandbox não conectava nunca mais. O mesmo token não podia ser revogado ao apagar a sandbox, nem a `AGENT_KEY` trocada sem desconectar todas e recusar os webhooks.

## Decisão

- **Dois segredos, com papéis separados.** O **token de acesso** vale pouco (1 hora por padrão), é assinado com HMAC e o Relay o confere sozinho. A **credencial de renovação** é sorteada, serve só para pedir o próximo token e não tem prazo: uma sandbox suspensa por meses volta.
- **A credencial troca a cada uso**, com um número crescente. O control plane guarda só o hash. Valem a última usada e a última entregue, então uma queda em qualquer ponto da troca não tranca a sandbox. A regra inteira está [abaixo](#qual-credencial-vale).
- **Reutilizar uma credencial já superada é sinal de cópia.** Não dá para saber quem é a sandbox e quem é a cópia: o acesso das duas cai, a sandbox é suspensa, e o fato vai para a auditoria (`sandbox.access_reused`). Retomar recria o ambiente, sobre os mesmos volumes, com outra credencial. Só uma credencial assinada pela plataforma, e do container de agora, tem esse efeito.
- **A renovação passa pelo Relay**, único endereço da plataforma que a sandbox alcança, com limite de tentativas por endereço de origem: quem inventa pedidos em nome de uma sandbox não gasta as dela. Quem decide é o control plane, que confere também se a sandbox está ligada e se o dono ainda tem acesso.
- **A identidade não acompanha a home.** O `agentd` guarda a credencial atual num arquivo `0600`, cifrado com uma chave derivada da que está no ambiente do container e amarrado ao ID da sandbox. Copiado para outra sandbox, o arquivo não abre.
- **Os programas da sandbox não recebem o token.** O git o pede a cada operação, por um socket local, e as ferramentas da plataforma passam por um endereço em `127.0.0.1` em que o `agentd` põe o token do momento. Um agente aberto há dias continua funcionando depois da troca.
- **Revogar é avisar o Relay:** ao apagar, suspender ou bloquear a pessoa, ele recusa os tokens emitidos até ali e fecha as conexões.
- **Duas chaves durante a troca**, a atual e a anterior, nos dois serviços. Só a atual assina. Os webhooks são aceitos com o segredo de qualquer uma, e a plataforma avisa quais ainda usam o antigo. O segredo de um gatilho vale só enquanto a chave dele estiver na configuração.
- **A plataforma percebe que a chave mudou.** Ela guarda uma impressão da chave da última partida: um HMAC com rótulo próprio, nunca a chave. Trocada sem a anterior, os segredos antigos são recusados, e o log e a auditoria (`platform.key_changed`) dizem o que falta. A impressão não facilita testar chaves: um token assinado, que toda sandbox tem, já permitia o mesmo, com o mesmo custo.
- **Segredos sorteados do GitLab continuam.** São de gatilhos de antes de o segredo sair da chave, e só o hash os confere. A plataforma os marca na primeira partida em que guarda a impressão. Um segredo derivado de uma chave trocada antes disso é indistinguível de um sorteado: também segue aceito, e o log aponta o gatilho.
- **Repetir a mesma credencial é percebido.** Quem não consegue gravar a nova segue com a atual, e uma cópia pode fazer o mesmo. Depois de 3 renovações seguidas assim (`CP_AGENT_REPEAT_LIMIT`), a plataforma avisa o dono e registra `sandbox.access_repeated`. Só conta uma repetição a cada metade do prazo do token, para uma rede que perde respostas não disparar o aviso. Ela não corta o acesso: quase sempre é o disco cheio.
- **O prazo é uma opção:** a organização o define, de 1 minuto a 24 horas, e o time só pode encurtá-lo.
- **Imagens antigas continuam entrando** com um token inicial de 30 dias, recusado assim que a sandbox renova pela primeira vez, e também depois de recriá-la. Isso inclui a imagem que não renova cujo container foi removido por fora: o token inicial dele deixa de valer quando outro é criado. Vencido, retomar recria o ambiente. A instalação pode desligá-lo.

## Qual credencial vale

As credenciais de um container formam uma cadeia numerada. Um container novo, no lugar de um que saiu ou foi cortado, começa outra. A primeira linha que servir decide:

| A credencial apresentada | O que acontece |
|---|---|
| Qualquer uma, com o acesso cortado | Recusada, até retomar |
| A última usada (atual) | Aceita: a resposta anterior pode ter se perdido |
| A última entregue (pendente) | Aceita |
| Posta num container que pode ter ficado de uma criação que falhou | Aceita, até a primeira renovação |
| Sem a assinatura de uma chave em uso | Recusada, sem efeito |
| De número acima da última emitida | Aceita: o banco voltou no tempo, numa restauração. Mais de 10 milhões acima, recusada, para o número não chegar ao fim |
| De número abaixo do começo da cadeia | Recusada, e vai para a auditoria (`sandbox.access_stale`), no máximo uma vez por hora. **Não corta a sandbox:** senão, quem guardasse uma cópia velha a derrubaria a cada retomada |
| O resto: da cadeia de agora, e já superada | Reuso: corta o acesso, suspende e vai para a auditoria |

O corte é gravado antes de tudo. Se quem pediu desistir, se a sandbox estiver no meio de uma operação ou se a plataforma reiniciar, a suspensão e o registro acontecem assim que der.

## Alternativas consideradas

- **Certificado de cliente por sandbox (mTLS):** pede uma autoridade certificadora, com emissão e revogação próprias, e o TLS precisaria chegar inteiro ao Relay. Resolve o mesmo problema com mais peças. Fica para quem exigir.
- **Trocar o token ao retomar:** o ambiente de um container não muda. Recriá-lo toda vez apagaria o que a pessoa instalou fora do workspace.
- **Consultar o control plane a cada chamada:** o terminal e o git parariam a cada reinício dele.
- **Guardar as revogações do Relay no banco:** o Relay deixaria de ser um processo sem estado, para cobrir uma janela que o prazo do token já limita.
- **Recusar só a cópia, no reuso:** quem copiou pode ter renovado antes da sandbox, e a recusada seria a verdadeira.

## Consequências

- **O agente ainda alcança o acesso da própria sandbox.** Ele roda com o mesmo usuário do `agentd`: pode usar o endereço local e o socket, ler a memória do processo e o arquivo da credencial. A decisão limita por quanto tempo e em que lugar um token copiado serve; não o esconde do agente.
- **Uma cópia serve por algum tempo antes de ser percebida.** Se a cópia e a sandbox renovam e cada uma passa a usar a credencial nova que recebe, o reuso aparece quando uma apresenta a que a outra já superou, no máximo na segunda renovação de cada uma: menos de duas vezes o prazo do token. Uma cópia que renova uma vez só pode não ser percebida, e a que leva apenas o token nunca é: as duas servem até o token vencer. Com a sandbox desconectada, a cópia renova à vontade até a verdadeira voltar.
- **Se a sandbox não consegue gravar a credencial, a plataforma avisa, mas não sabe se há uma cópia.** O `agentd` segue com a atual, que é aceita quantas vezes for, e a cópia pode fazer o mesmo. O disco cheio causa isso, e o agente também: ele roda com o mesmo usuário e pode tirar a permissão de escrita da pasta. Com o prazo padrão, o aviso sai em cerca de duas horas, e a cópia serve até alguém agir. Suspender só interrompe a cópia: retomar liga o mesmo container, com a mesma credencial. Para cortá-la, é preciso [trocar o container](../operations/chave-dos-agentes.md#cortar-uma-cópia-que-não-foi-percebida).
- **Um pedido atrasado pode passar por cópia.** Se a sandbox desiste de um pedido, repete-o, guarda a resposta do segundo e só então o primeiro é processado, a credencial guardada já foi superada: a sandbox é suspensa, e retomar a recria. É raro, porque desistir fecha a conexão e o Relay e o control plane abandonam o pedido. Aceitar as duas respostas esconderia uma cópia que renova junto com a sandbox, e numerar os pedidos daria à cópia um meio de trancar a verdadeira.
- **As chamadas em andamento terminam.** A revogação fecha os terminais e recusa as chamadas novas, mas não interrompe um git ou uma ferramenta que já começou.
- **O endereço local das ferramentas não limita o tamanho do pedido.** Só o usa quem já tem a chave local, dentro da sandbox. O control plane limita o que recebe.
- **Com o Relay sem responder, apagar ou suspender leva até 19 segundos a mais.** O control plane tenta avisá-lo da revogação 3 vezes, com até 5 segundos cada e pausas de 2. Se nenhuma der certo, ele segue e registra no log.
- **Com a plataforma sem responder, a sandbox leva até 10 segundos a mais para ligar.** É quanto o `agentd` espera pela primeira renovação. Depois ele segue sem ela e continua tentando.
- **Atrás de um proxy, as sandboxes podem dividir o endereço de origem.** A cota de quem tem credencial assinada é por endereço e sandbox, mas a dos pedidos sem assinatura válida é uma só. Isso pesa apenas na volta das que ficaram suspensas durante a troca da chave. O cabeçalho `X-Forwarded-For` não conta: quem pede o escreve.
- **O Relay esquece as revogações ao reiniciar.** Um token copiado antes volta a valer até vencer, no máximo o prazo configurado mais 30 segundos. O git e as ferramentas continuam recusados, porque o control plane confere o estado da sandbox.
- Relógios com mais de 30 segundos de diferença entre o control plane e o Relay fazem tokens serem recusados.
- Se a home se perder e o container continuar, o `agentd` volta à credencial do ambiente, já superada, e isso conta como reuso: a sandbox é suspensa, e retomar a recria.
- Restaurar um backup não tranca as sandboxes: a credencial delas é mais nova que a do banco, e a assinatura prova que saiu da plataforma. Isso exige a `AGENT_KEY` da cópia.
- Trocar a chave passa a ser rotina: [guia](../operations/chave-dos-agentes.md).
