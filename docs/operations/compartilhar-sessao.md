# Compartilhar uma sessão

Quem é dono de uma sandbox pode deixar outra pessoa ver uma sessão ao vivo, para tirar uma dúvida ou revisar junto. Ela vê a tela e não digita. Se você deixar, ela também [sugere textos](#sugerir), que só chegam ao agente quando você aceita. Você também pode [mostrar as mudanças e os anexos](#mostrar-mudanças-e-anexos) e, se a organização permitir, [abrir a aplicação](#abrir-o-preview) que roda na sandbox e [dar o controle](#dar-o-controle) por alguns minutos.

Para outra pessoa **continuar** o trabalho, em vez de ver o seu, [passe adiante](#passar-adiante).

## Convidar

1. Abra a sessão e clique em **Compartilhar**, no cabeçalho. Em telas estreitas, está no menu **…**.
2. Escolha uma pessoa do seu time ou o time todo. Se a organização deixar, também dá para convidar alguém de fora, pelo e-mail.
3. Escolha o que a pessoa pode fazer: **Só ver** ou **Ver e sugerir**.
4. Escolha por quanto tempo. A proposta é de 2 horas.

A sessão aparece para a pessoa em **Compartilhadas comigo**, na barra lateral, em até 15 segundos. Se ela configurou os avisos do Google Chat, recebe também o link.

Convidar **o time** convida quem está nele naquele momento. Quem entrar depois não vê. Convidar de novo a mesma pessoa troca o prazo e o que ela pode fazer.

## Quem está vendo

Quando alguém entra, um aviso diz quem é, e o botão **Compartilhar** vira um olho com a contagem, que fica à vista em qualquer largura. O painel mostra cada pessoa com acesso e até quando.

## Mostrar mudanças e anexos

Todo convite nasce só com a tela. Em **Compartilhar**, abra **Mudanças e anexos** ao lado do nome da pessoa e ligue o que ela pode ver. Ela só lê: não edita nem envia arquivos.

| Permissão | O que a pessoa vê | O que conferir antes |
|---|---|---|
| **Mudanças** | Os commits, os arquivos mudados e o diff de cada um | **É da sandbox inteira**, também o que as outras sessões dela mudaram: o repositório é um só, e não há como separar. **Inclui o que não foi commitado e os arquivos novos:** um `.env` fora do `.gitignore` aparece com as senhas dele. O que você pediu aos agentes não aparece |
| **Anexos** | Os arquivos da pasta de anexos desta sessão, para baixar: os que você enviou e os que enviar depois | Podem ter senhas e chaves. Um programa da sandbox, como o agente, também pode pôr arquivos ali. O que já foi baixado fica com a pessoa |

Se você convidou um time, dá para ligar de uma vez para **Todos do time**. Quem foi convidado pelo nome não entra nessa escolha, e quem entrar no time depois não ganha nada.

Desligar vale na hora e interrompe um download no meio. O painel da pessoa fecha em até 5 segundos, com um aviso. A permissão acaba também com o convite, pelos motivos de [Parar](#parar), e em mais dois casos, em que a pessoa continua vendo a tela:

- a organização ou o time desliga a regra. Ligá-la de novo **não** devolve a permissão: é preciso você ligar outra vez;
- a sandbox sai do time, ou vai para outro que vocês dois também dividem.

Os anexos chegam como arquivo, sem abrir no navegador, e a plataforma não os verifica. Aparecem os 200 mais novos, e um caractere invisível no nome vira `�`. **Quem recebe não deve supor que foi você quem enviou:** abra só o arquivo que espera.

## Abrir o preview

A pessoa usa no navegador dela a aplicação que o agente subiu numa porta da sandbox. **Vem desligado:** um administrador liga **Deixar abrir o preview**, em **Configurações → Times**, e o preview das sandboxes também precisa estar permitido.

1. Com a aplicação no ar, clique em **Compartilhar** e abra a linha de permissões abaixo do nome da pessoa.
2. Em **Preview**, escolha a porta. Só aparecem as que estão abertas agora.
3. A pessoa clica em **Abrir a aplicação**, na tela da sessão. Se nada responde na porta, a tela dela diz que a aplicação não está no ar.

**Ela age na aplicação como você agiria.** A aplicação roda na sua sandbox, com tudo o que a sandbox alcança: se um botão apaga dados ou chama um serviço com uma chave sua, ele funciona para ela também. Vale o que estiver respondendo na porta, agora ou depois, mesmo que o agente troque o programa.

O endereço é de uma pessoa e de uma porta. **Repassado, não abre:** quem o recebe cai no login da plataforma e, depois, numa recusa. A aplicação não fica sabendo quem está usando.

Escolher **Desligado**, ou outra porta, corta na hora, inclusive um WebSocket ou um download no meio. O acesso também cai com o login da pessoa, com o convite, pelos motivos de [Parar](#parar), e quando a organização ou o time desliga a regra ou o preview das sandboxes. Ligar a regra de novo **não** devolve a permissão. Se a plataforma ficar sem o banco de dados, nada novo abre, e o que está aberto fecha em cerca de um minuto e meio se ela não voltar.

O que a página já guardou no navegador da pessoa continua lá, sem alcançar mais a sandbox.

## Sugerir

Quem você convida com **Ver e sugerir** tem um campo abaixo da tela da sessão. O que ela escreve espera por você: **nada chega ao agente sem o seu aceite.**

1. A sugestão aparece no botão **Sugestões**, no cabeçalho, e marca a sessão na lista e nos alertas. O painel não abre sozinho.
2. Abra e leia. O texto é exatamente o que o agente vai receber, numa linha só e com o nome na frente: `Sugestão de Bia: rode os testes de integração`.
3. **Aceitar** digita o texto e envia. **Recusar** o descarta. A pessoa vê a resposta.

**O agente trata o texto aceito como um pedido seu**, com as suas contas e permissões. Leia como leria um comando que alguém pediu para você rodar.

### Quando dá para aceitar

Só com o agente parado, à espera de uma instrução. Fora disso, a sugestão continua esperando:

| O agente | O que fazer |
|---|---|
| Está trabalhando | Aceite quando ele parar |
| Pede permissão, pergunta ou mostra um plano | Responda no terminal antes. O Enter da sugestão responderia por você |
| Acabou de abrir, foi interrompido, parou com um erro ou terminou | Mande uma instrução, ou copie o texto e cole |
| É de um tipo que a plataforma não sabe ler, como o OpenCode | **Copiar** e colar no terminal |

Se pode haver algo escrito na linha, o painel pede que você confirme que ela está vazia, porque a plataforma não enxerga o que está nela. Isso acontece quando você digitou algo depois da última instrução, ou mandou uma mensagem com o agente ainda trabalhando. Olhe a linha antes de confirmar: o texto entraria depois do que estiver nela.

Se o repositório tem um hook `Stop` que faz o Claude Code continuar sozinho, ele pode aparecer como parado enquanto trabalha. A sugestão aceita nesse momento entra na fila dele e é lida em seguida.

### Limites

- Até 2.000 caracteres. Quebras de linha viram espaço.
- São recusados textos com caracteres que não aparecem para quem lê, inclusive os de emojis compostos, e os que parecem ter uma senha ou chave.
- Até 3 sugestões esperando por pessoa e 10 por sessão, e 20 por hora de cada pessoa.
- Uma sugestão vence em 30 minutos, ou antes, com o convite. A resposta some em 24 horas.
- Se você configurou os avisos do Google Chat, recebe um a cada 5 minutos, no máximo, por sessão. Ele não traz o texto.

Para mudar o nível de quem já foi convidado, use **Deixar só ver** ou **Deixar sugerir**, ao lado do nome. O prazo continua o mesmo. Tirar a permissão descarta o que ainda espera.

## Dar o controle

Quem está no controle **digita no seu terminal como se fosse você**. Lê os arquivos, as [variáveis](variaveis.md), inclusive as do time, e as chaves que ele alcança, usa o login do agente e publica com as suas contas de código. Só dê a quem você deixaria usar o seu computador. Para a pessoa trabalhar com as contas dela, [passe adiante](#passar-adiante).

**Vem desligado.** Um administrador liga **Deixar dar o controle**, em **Configurações → Times**.

1. Com a pessoa vendo a sessão, abra **Compartilhar** e clique em **Dar o controle**.
2. Leia o aviso, escolha por quanto tempo e confirme. A proposta é de 15 minutos.
3. A pessoa clica em **Assumir o controle**, na tela dela. Até lá, você digita normalmente, e **Cancelar** retira a oferta.

Uma faixa acima do seu terminal diz quem está no controle e até quando. **Mais tempo** conta mais 15 minutos a partir de agora.

### Retomar

- **Digite no terminal.** O controle volta antes de a sua tecla chegar, mesmo que a pessoa esteja sem conexão. A tecla cai sobre o que já estiver na linha. Se for o Enter, ele só retoma, para não enviar o que a pessoa deixou escrito: confira a linha e aperte de novo.
- Ou clique em **Retomar o controle**, que não digita nada.

### Fique por perto

Se você passar 5 minutos sem usar a plataforma, o controle acaba, mesmo com a tela aberta. Um administrador pode mudar esse tempo.

Um minuto antes, a tela pergunta **Você ainda está aí?**. Clique em **Estou aqui** para a pessoa continuar, ou em **Retomar o controle**. Mexer na página também renova o tempo, mas a pergunta fica até você escolher. A resposta não digita nada no terminal, e o foco não volta a ele sozinho: clique nele para digitar. Só conta o uso no navegador em que a sessão está aberta.

O prazo é para esquecimentos. Antes de sair de perto, retome o controle ou feche a sessão.

### Quando o controle acaba

Ao retomar, a pessoa volta a só ver. O controle acaba também quando:

| O que acontece | O que a pessoa pode fazer depois |
|---|---|
| O prazo do controle vence, ou ela o devolve | Só ver |
| Você fecha a sessão ou perde a conexão | Só ver |
| Você passa o tempo da regra sem usar a plataforma | Só ver, com o motivo na tela |
| A organização ou o time desliga a opção | Só ver |
| O convite acaba, por qualquer motivo de [Parar](#parar) | Nada: a tela fecha |

O corte é no servidor e na hora, mesmo no meio de uma palavra. **O que já chegou ao terminal não se desfaz**, e um processo que a pessoa deixou rodando continua. Confira o que ela fez e, na dúvida, troque as senhas e chaves que a sandbox alcança.

### O que fica registrado

A partir da primeira tecla da pessoa, os commits, MRs e comentários do agente nessa sandbox dizem que ela também a conduziu, inclusive depois de você retomar: [como aparece](autoria-no-git.md). A auditoria guarda quem deu, quem assumiu e por que acabou, e nunca o que foi digitado.

### Limites

- Uma pessoa por vez em cada sandbox, e só quem divide um time com você.
- Você precisa estar com a sessão aberta e [por perto](#fique-por-perto).
- O controle não abre mudanças, anexos nem o preview, que têm [permissão própria](#mostrar-mudanças-e-anexos). O tamanho da tela continua só seu.

## Parar

No mesmo painel, **Parar** encerra o acesso de uma pessoa e **Parar com todos**, o de todas. A tela delas fecha na hora, com o motivo.

O acesso também acaba quando:

| O que acontece | Quando fecha |
|---|---|
| O prazo vence | na hora |
| A sessão é encerrada, ou a sandbox é suspensa ou apagada | na hora. Ao retomar, é preciso convidar de novo |
| Você ou a pessoa sai do time que os liga, ou ele é apagado | na hora. Voltar ao time não refaz o convite |
| Um de vocês é bloqueado | na hora |
| A organização ou o time restringe a regra | na hora |
| Quem vê passa a `auditor`, ou passa a `admin` e o convite foi ao time, ou o login vence | em até 15 segundos |

## O que a pessoa vê

**Tudo o que aparecer na tela a partir da entrada**, inclusive senhas, chaves e códigos de login. Quando o agente pede login numa sessão compartilhada, a tela lembra disso e oferece parar.

**Encerrar o acesso não desfaz o que já foi visto.** Se um segredo apareceu, troque-o.

O que ela **não** alcança:

- digitar, colar ou usar o mouse na sessão, a não ser que você [dê o controle](#dar-o-controle), nem mudar o tamanho da sua tela. Uma sugestão é um texto que espera você, e não uma tecla;
- o que o agente copia para a área de transferência;
- outras sessões da mesma sandbox e a atividade;
- o preview, a não ser que você [o abra](#abrir-o-preview), e só a porta escolhida;
- as mudanças e os anexos, a não ser que você [os mostre](#mostrar-mudanças-e-anexos);
- suas contas de código e variáveis, a não ser que apareçam na tela.

Alguém vendo, ou usando o preview, não conta como uso: a sandbox suspende por ociosidade como antes, e os avisos do agente continuam chegando a você.

**Se você gravar a sessão**, a tela da pessoa diz isso o tempo todo, e quem entra lê o aviso antes de ver qualquer coisa. Quem acompanhou não recebe a gravação: [como gravar](gravar-sessoes.md).

## Quem pode ser convidado

Por padrão, quem divide um time com você. O que é de um time fica nele: numa sandbox do time Dados, só dá para convidar quem é do Dados. Uma sandbox que juntou arquivos de mais de um time não pode ser compartilhada.

**Um administrador só vê a sessão se você o convidar pelo nome.** O papel dele não abre nada, e o convite ao time não o alcança, nem se ele for do time. Convidado, ele segue as mesmas regras: vê e, se você deixar, sugere, com prazo e registro. Auditores não podem ser convidados.

## Passar adiante

A outra pessoa continua o trabalho **numa sandbox dela**, a partir do branch que você enviou ao git e de um resumo seu. A sua sandbox continua com você, e só você entra nela.

| Vai | Não vai |
|---|---|
| O branch, como está no servidor de código | Commits, arquivos e stashes que você não enviou |
| O título da sandbox | A conversa com o agente |
| O resumo que você escrever | O login do agente, as suas contas de código, as suas variáveis e as do time |
| | Arquivos fora do git, como um `.env`, e os anexos |

### Oferecer

1. Envie o branch ao git, com a sandbox ligada.
2. No menu **…** da sandbox, escolha **Passar adiante** e a pessoa.
3. Confira o branch. Se algo só existe na sandbox, a tela conta o quê e pede que você marque **Passar assim mesmo**. Se o servidor de código não tem o branch, é preciso enviá-lo antes.
4. Confira o **título**: é o da sua sandbox, que o agente pode ter escrito. Para mudar, renomeie a sandbox antes.
5. Revise o **resumo**. Ele vem com o assunto, os commits e, se o agente informa, como ele terminou. As instruções que você deu não entram. Complete o que falta. São até 4.000 caracteres.
6. Clique em **Oferecer**.

**A pessoa lê o resumo inteiro e pode passá-lo ao agente dela.** A plataforma recusa um resumo ou um título que pareça ter uma chave ou que traga o valor de uma variável sua, mas não reconhece todo segredo.

A oferta vale 7 dias, e a sandbox tem uma por vez. Abra **Passar adiante** de novo para ver ou **cancelar**. O que você enviar ao mesmo branch até a resposta também vai. Se você configurou os avisos do Google Chat, recebe um quando a pessoa responder ou a oferta vencer; o desfecho fica também na atividade da sandbox.

### Receber

A oferta aparece em **Passadas para você**, na barra lateral, em até 15 segundos, e no Google Chat, se você configurou os avisos.

1. Leia o resumo. É texto puro: endereços não viram links.
2. Escolha o blueprint, a conta de código e o tamanho, como em qualquer sandbox nova. Se a original é de um time, a sua fica nele. Um blueprint salvo pode manter o branch que veio com ele; a tela avisa quando isso é possível, também no **Automático**.
3. **Aceitar e criar sandbox**, ou **Recusar**. Quem ofereceu não vê o motivo nem a situação das suas contas.

**O código do branch roda com as suas contas.** Aceite se confia em quem enviou.

Ao abrir a primeira sessão, deixe marcado **Começar com o resumo** para o agente recebê-lo. Ele é avisado de que o texto é de outra pessoa e espera as suas instruções. Um agente que não recebe mensagem ao abrir mostra o texto para copiar. O resumo fica com a sandbox: dá para usá-lo de novo em outra sessão. Trocar o blueprint cria outra sandbox no lugar, e o resumo não vai com ela: copie-o antes.

### Quem pode receber, e quando a oferta acaba

Vale a regra dos convites, em [Quem pode ser convidado](#quem-pode-ser-convidado): em geral, quem divide um time com você, e o que é de um time fica nele. Uma sandbox com conteúdo de mais de um time não passa adiante.

A oferta acaba com a resposta, o cancelamento e o prazo. Também quando um dos dois sai do time que os liga ou é bloqueado, quando a organização ou o time restringe a regra e quando a sandbox original é apagada ou troca de blueprint, porque a troca cria outra. Depois do aceite, a sandbox nova é da pessoa, e nada disso a alcança.

## As regras

Em **Configurações → Times**, o administrador escolhe para a organização e para cada time:

| Opção | Padrão | O que muda |
|---|---|---|
| **Convidar para acompanhar** | ligado | Desligado, ninguém compartilha |
| **Deixar sugerir** | ligado | Desligado, os convites são só para ver |
| **Deixar mostrar as mudanças** | ligado | Desligado, só o dono lê os commits e os diffs. Ligado, ele ainda escolhe quem os vê |
| **Deixar mostrar os anexos** | **desligado** | Ligado, o dono escolhe quem pode baixar o que foi enviado na sessão |
| **Deixar abrir o preview** | **desligado** | Ligado, o dono escolhe quem usa a aplicação de uma porta. Só vale onde o preview das sandboxes é permitido |
| **Deixar dar o controle** | **desligado** | Ligado, o dono deixa quem acompanha digitar por pouco tempo. Só vale entre quem divide um time |
| **Prazo máximo do controle** | 30 minutos | De 5 minutos a 1 hora |
| **Espera pelo dono ausente** | 5 minutos | De 3 a 15 minutos. Se o dono passar esse tempo sem usar a plataforma, o controle acaba |
| **Deixar passar o trabalho adiante** | ligado | Desligado, ninguém passa um trabalho a outra pessoa. Não depende de **Convidar para acompanhar** |
| **Convidar quem é de fora do time** | desligado | Ligado, o dono convida pelo e-mail qualquer pessoa da plataforma, e pode passar o trabalho a ela |
| **Prazo máximo do convite** | 1 dia | De 5 minutos, pela API, a 7 dias |

O time só restringe, e a escolha dele vale para as sandboxes dele. **Restringir encerra na hora os convites e as ofertas que deixarem de valer** e encurta os que passam do novo prazo. Desligar as sugestões não encerra o convite: ele passa a ser só para ver. Desligar o controle, as mudanças, os anexos ou o preview os corta na hora, e a pessoa continua vendo a tela. Cada sessão pode ter até 100 convites e 10 pessoas vendo ao mesmo tempo, cada uma em até 3 janelas.

## Auditoria

Em **Configurações → Auditoria** ficam quem convidou quem e até quando, quem começou e parou de ver, e por que cada convite acabou. Também quem sugeriu, aceitou, recusou ou retirou, o tamanho do texto e se ele chegou. De mudanças e anexos, quem mostrou a quem, quem deixou de mostrar e quem baixou qual anexo; o nome do arquivo só aparece para o dono da sandbox. Do preview, quem abriu a quem, qual porta, e cada vez que a pessoa o abriu, sem o que ela viu. Do controle, quem deu a quem, quando a pessoa assumiu e por que acabou. De um trabalho passado adiante, ficam quem ofereceu a quem, o branch e o desfecho. O texto das sugestões e dos resumos, o que se digita e o que aparece na tela não são gravados.

## Se não funcionar

| O que aparece | O que fazer |
|---|---|
| "Não dá para abrir mais uma tela" | Já há 10 pessoas vendo, ou você já a tem em 3 janelas. Feche uma e tente de novo |
| "Esta sessão não pode ser acompanhada" | A sandbox foi criada antes deste recurso. Abra a sessão numa sandbox nova: retomar não basta |
| "Esta sessão não está compartilhada com você" | O prazo acabou, o convite foi encerrado ou o link é de outra pessoa. Peça outro |
| "Você não pode mais abrir esta aplicação" | O prazo acabou, ou o dono fechou o preview ou trocou a porta. Volte à sessão compartilhada e veja se **Abrir a aplicação** ainda aparece |
| "Nenhuma porta aberta agora" | Nada responde numa porta da sandbox. Peça ao agente para subir a aplicação e abra o painel de novo |
| "Não dá para saber se este agente está pronto para receber texto" | O agente não avisa a plataforma quando para, acabou de abrir, ou a sandbox foi criada antes das sugestões. Copie e cole no terminal |
| "O texto está na linha do terminal, sem enviar" | Algo mudou entre a colagem e o Enter, como um pedido de permissão. Confira a linha e tecle Enter, ou apague |
| "Não foi possível confirmar se chegou" | A sandbox não respondeu a tempo. Olhe o terminal antes de repetir: a plataforma nunca envia de novo sozinha |
| **Mudanças** ou **Anexos** não aparece para ligar | A organização ou o time não deixa mostrar |
| **Anexos** está desabilitado, e o texto diz que a sandbox é de antes deste recurso | As mudanças funcionam nela; os anexos, não. Abra outra sandbox |
| Um anexo antigo não está na lista | Ele foi enviado em outra sessão. Envie-o de novo nesta |
| "Você já tem 6 leituras de mudanças e anexos em andamento" | O limite soma todas as sessões que você acompanha. Espere uma terminar |
| "O download foi interrompido" | O acesso acabou no meio, a conexão caiu ou a sandbox parou de enviar. Se **Anexos** ainda aparece, baixe de novo |
| **Dar o controle** não aparece | A organização ou o time não liga a opção, ou a pessoa não divide um time com você |
| "esta sandbox é de antes deste recurso" | Crie outra sandbox. Nesta, a pessoa só acompanha |
| "A plataforma está sendo atualizada" | Uma parte dela ainda é da versão anterior. Tente em alguns minutos: o convite continua valendo. Se não passar, avise quem administra: o Relay precisa ser [atualizado](versoes.md) |
| O controle acabou com você na frente da tela | Você passou o tempo da regra sem clicar, digitar nem rolar a página. Dê o controle de novo e, quando a tela perguntar, clique em **Estou aqui** |
| "Só dá para dar o controle a quem está vendo" | Peça para a pessoa abrir a sessão |
| "há sugestões demais" | Espere uma resposta, ou retire uma das que enviou |
| O botão **Compartilhar** não aparece | A organização ou o time desligou a opção, ou a sessão não é sua |
| "não é possível compartilhar com este e-mail" | A pessoa ainda não entrou na plataforma, ou não divide um time com você |
| **Passar adiante** não aparece no menu | A sandbox não tem repositório, a organização ou o time desligou a opção, ou a sandbox não é sua |
| "O servidor de código ainda não tem o branch" | Envie o branch e clique em **Conferir de novo** |
| "O origin do git não é o repositório desta sandbox" | O `origin` aponta para outro repositório, como um fork, e a pessoa receberia o código do original. Aponte-o de volta com `git remote set-url origin`, envie o branch e tente de novo |
| "Esta sandbox é de uma versão anterior" | Ela não sabe dizer se o branch foi enviado. Envie-o, crie outra sandbox nesse branch e passe adiante por ela |
| "Esta oferta não vale mais" | Ela venceu, foi cancelada ou já teve resposta. Peça outra |
| A sandbox que você recebeu veio sem o código | A sua conta não lê o repositório, ou o branch foi apagado. Acerte a conta e peça outra oferta |

As decisões estão no [ADR 0021](../adr/0021-compartilhar-sessao.md), sobre compartilhar, no [ADR 0025](../adr/0025-sugerir-na-sessao.md), sobre sugerir, no [ADR 0042](../adr/0042-mudancas-e-anexos-no-convite.md), sobre mudanças e anexos, no [ADR 0034](../adr/0034-conduzir-a-sessao.md), e no [ADR 0055](../adr/0055-dono-ausente-e-relay-antigo.md), sobre dar o controle, e no [ADR 0027](../adr/0027-passar-adiante.md), sobre passar adiante.
