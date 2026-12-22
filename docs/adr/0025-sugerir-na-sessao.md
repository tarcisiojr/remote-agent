# 0025 — Sugerir numa sessão compartilhada, com o aceite do dono

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

Quem acompanha uma sessão vê o problema e não tem como ajudar sem sair da plataforma. O [ADR 0021](0021-compartilhar-sessao.md) previu o nível seguinte: a pessoa escreve, e o texto só chega ao agente se o dono aceitar.

O difícil não é guardar o texto, e sim entregá-lo. Um terminal não diz o que vai fazer com um Enter: com o agente à espera de permissão, o mesmo Enter que enviaria a sugestão aprovaria um comando. E o texto é de outra pessoa, mas roda com as contas do dono.

## Decisão

- **Nada é digitado sem o aceite, e só com o agente parado à espera de uma instrução.** Trabalhando, pedindo permissão, perguntando ou recém-aberto, o aceite é recusado, e a sugestão continua esperando. Não há fila que envie depois: quando o agente parasse, o dono já não estaria olhando.
- **Quem sabe se o agente está parado é o adaptador do client**, pelos avisos dele. Com um client que a plataforma não sabe ler, ela só oferece copiar o texto. Digitar às cegas daria, nesse caso, um Enter para a pergunta errada.
- **O `agentd` confere três vezes:** antes de começar, com o texto pronto para colar e entre a colagem e o Enter. Um pedido de permissão, uma tecla ou uma colagem no meio-tempo cancela o Enter. Numa sessão, um texto por vez: o que a plataforma digita não se mistura.
- **O que o dono lê é o que o agente recebe, byte a byte.** O texto é imutável e vai ao dono já na forma final. O aceite devolve o resumo criptográfico do que ele leu, e outro texto é recusado. Quem quer mudar uma palavra copia e cola.
- **Uma linha, com o nome na frente:** `Sugestão de Bia: …`. Quebras viram espaço, porque cada uma seria um Enter. O nome diz de quem é e impede que o texto comece com um sinal de comando do client, como `/` ou `!`. Caracteres que não se veem, que mudam a direção do texto ou que controlam o terminal são recusados, e não retirados: o dono não leria o que a pessoa escreveu.
- **Uma sugestão é digitada no máximo uma vez.** O aceite a reserva no banco antes de chamar a sandbox. Se a resposta não vem, ela fica como "não se sabe" e nunca é repetida, nem quando o control plane reinicia.
- **É um nível do convite, e não um acesso novo.** Vale tudo do ADR 0021: prazo, sessão, times, quem administra só convidado pelo nome. O convite que já existe continua só para ver. A organização liga ou desliga (`suggest`, ligado), e o time só desliga.
- **O texto não sai da tela dos dois.** Auditoria, registros, avisos e webhooks dizem quem, quando, o tamanho e o que houve com ele. As sugestões respondidas somem em 24 horas, e nenhuma volta de um backup.

## Alternativas consideradas

- **Digitar sempre e deixar o dono apertar Enter:** o texto cairia por cima do que ele está escrevendo, e num menu cada letra pode ser uma escolha.
- **Olhar a tela para saber se o agente parou:** cada client desenha a sua, que muda a cada versão, e o próprio agente escreve nela. Um texto na tela passaria por um prompt.
- **Mandar por uma ferramenta da plataforma, em vez do terminal:** o agente parado não consulta ferramentas, e o texto chegaria como dado de terceiros, que ele é instruído a não obedecer.
- **Deixar o dono editar antes de aceitar:** a sugestão deixaria de ser da pessoa cujo nome vai na frente.
- **Aceitar sozinho as de quem o dono confia:** seria o nível de conduzir com outro nome, sem quem olhe.

## Consequências

- **Aceitar é fazer o pedido.** O agente trata o texto como instrução do dono, com as contas e permissões dele, e um pedido inocente pode levá-lo a ler algo hostil. O painel diz isso. Vale o mesmo para o que o dono cola hoje.
- **O estado vem de dentro da sandbox do dono.** Um programa comprometido nela pode mentir que o agente está parado. Quem controla a sandbox já age com aquelas contas, então não ganha acesso novo.
- **Sobra uma fração de segundo.** O terminal não tem "digite só se": entre a última conferência e o Enter, o dono ainda pode teclar.
- **A plataforma não enxerga a linha do terminal, e na dúvida pergunta.** Ela só dá a linha por vazia se nada foi digitado, ou se a última tecla do dono foi um Enter com o agente parado e o client avisou, em até 5 segundos, que recebeu a instrução. O aviso sozinho não serve: o Claude Code também avisa quando uma mensagem entra na fila e quando desperta sozinho, e nos dois casos o rascunho continua na linha. Fora disso, o dono confirma que ela está vazia. A pergunta sobra às vezes, por exemplo depois de mandar uma mensagem com o agente trabalhando.
- **Um hook do repositório pode fazer o agente continuar sem que se saiba.** O Claude Code avisa o fim do turno a todos os hooks de `Stop` ao mesmo tempo, e nada diz que um deles o mandou seguir. Até a próxima ferramenta terminar ou o próximo turno acabar, a plataforma acha que ele está parado. Uma sugestão aceita nesse intervalo entra na fila do client, como uma mensagem que o dono mandasse. Se surge um pedido de permissão, a regra dele volta a valer.
- Um agente que trabalha por muito tempo pode não parar antes de a sugestão vencer, em 30 minutos. Se incomodar, o prazo aumenta; a exigência de estar parado, não.
- Sandboxes criadas antes deste recurso têm um `agentd` que não o conhece: nelas, só dá para copiar.
- Emojis compostos, como os de família, são recusados: eles usam um caractere que não se vê.
