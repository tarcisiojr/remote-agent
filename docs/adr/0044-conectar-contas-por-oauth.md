# 0044 — Conectar contas de código por OAuth

- **Status:** Aceito; ampliado pela [ADR 0052](0052-robo-por-github-app.md), com o App instalado como robô do time
- **Data:** 2026-12-23

## Contexto

Cada pessoa cola na plataforma um token pessoal do GitLab ou do GitHub ([ADR 0012](0012-varias-contas-de-codigo.md)). É um segredo de vida longa, criado à mão, com permissões que cada um escolhe, e que passa pela área de transferência. A [ADR 0004](0004-credenciais-e-licencas.md) já previa trocá-lo por tokens curtos.

Os dois servidores dão um acesso que vence em horas e se renova com um segundo token, que vale **uma vez**. Isso traz um risco que o token pessoal não tem: duas renovações ao mesmo tempo, ou uma queda na hora errada, perdem a conta.

## Decisão

- **A conta é a mesma, com outra credencial.** `auth` diz se é `token` ou `oauth`, e quem usa a conta continua pedindo só um token. Trocar de um jeito para o outro não muda o id, e tudo o que aponta para ela segue.
- **GitLab por OAuth, e GitHub por GitHub App com autorização da pessoa.** O OAuth App do GitHub dá acesso a todos os repositórios dela e não vence. O App só alcança onde foi instalado, com permissões finas.
- **Quem administra cadastra a aplicação, uma por servidor.** O id fica no banco e o segredo, no cofre, sem rota que o devolva. O servidor e o id não mudam depois.
- **A volta só vale para quem saiu.** `state` aleatório, uso único, 10 minutos, preso à pessoa e à sessão do navegador, com PKCE. O endereço de retorno é fixo e nunca vem do pedido. Se a conta passaria a ser de outro usuário, a pessoa confirma antes.
- **Uma renovação por conta de cada vez, que não para se quem a pediu desistir.** Antes de gastar o token, a plataforma prova que o cofre grava. Os novos vão para o cofre em seguida; se ele falhar, ficam na memória, e a gravação é tentada até dar certo. Parar a plataforma espera as renovações e as autorizações em andamento.
- **Um 401 é uma pergunta, e não uma sentença.** Se já há um acesso mais novo do mesmo usuário, o pedido se repete uma vez com ele, no mesmo endereço. Se não há, a plataforma renova antes da hora: a recusa para a conta em seguida, e não horas depois. Isso acontece no máximo uma vez a cada 10 minutos por conta, porque um 401 também pode ser de outra coisa. O pedido com corpo, como o `git-upload-pack` do clone, não se repete, porque o corpo já foi enviado: o comando falha, e o próximo usa o acesso novo. Uma transferência que já começou não depende disso.
- **Só a recusa do servidor desconecta.** Falha de rede, do cofre ou do segredo da aplicação é passageira. Na recusa, a conta fica parada com o motivo, que aparece no sino da plataforma enquanto durar. Um webhook de aviso, se houver, recebe uma mensagem.
- **O token fica preso ao servidor, ao usuário e à aplicação** para os quais foi emitido. Se o banco disser outra coisa, ele não é entregue, venha do cofre ou da memória.
- **Apagar a conta revoga no servidor**, e a resposta só diz que deu certo com a confirmação dele. Uma conta parada nunca é dada como revogada: a recusa de uma renovação pode ser só de um token já gasto. Se outra conta tem a mesma autorização, só saem os tokens da apagada.
- **Bloquear não revoga.** A pessoa bloqueada já não usa nem renova, e o bloqueio se desfaz. A plataforma não apaga pessoas.
- **A organização pode recusar tokens pessoais novos.** Os que existem continuam, porque pará-los interromperia o trabalho sem ganho imediato, mas não podem ser trocados por outro token.
- **Um backup restaurado traz contas paradas.** A renovação da cópia já foi gasta, e usá-la poderia derrubar a plataforma de origem. Por isso, apagar uma conta restaurada ou conectá-la de novo não renova nem revoga o acesso que veio na cópia.

## Alternativas consideradas

- **Usar o login da plataforma para dar acesso ao código:** quem entra pode não ser quem publica, e o login pediria permissões de escrita a todos.
- **OAuth App do GitHub:** mais simples de instalar, mas com alcance total e sem vencer.
- **Token de instalação do GitHub App:** publica como o App, e não como a pessoa. Serve ao robô de um time, que fica para depois: a conta de time já é outro titular do mesmo modelo.
- **Renovar todas as contas de tempos em tempos:** manteria vivas contas que ninguém usa. A que ficar parada além do prazo do servidor pede para conectar de novo.
- **Guardar as autorizações abertas no banco:** sobreviveriam a um reinício, que obriga só a clicar de novo. O control plane roda com uma réplica.
- **Desligar os tokens existentes ao exigir a aplicação:** pararia gatilhos e tarefas de quem não está olhando.

## Consequências

- As travas e as autorizações abertas ficam na memória. Mais de uma réplica do control plane exige levá-las ao banco.
- Uma queda entre o servidor responder e o cofre gravar perde a conta, que pede para conectar de novo. O protocolo não dá como recuperá-la.
- Apagar a aplicação antes das contas impede revogá-las: o acesso acaba quando vence.
- Um proxy na frente da interface pode registrar a URL da volta, com o código de uso único. O [guia](../operations/conectar-por-oauth.md) diz como evitar.
- Uma versão anterior da plataforma não conhece essas contas: voltar atrás exige o backup de antes da atualização.
- Os testes usam servidores simulados com rotação de uso único. Falta provar com contas reais. A documentação do GitHub não diz se revogar só um token leva junto o de renovação dele, o que importa quando duas contas têm a mesma autorização, nem o que o git recebe depois de uma revogação.
- O GitHub documenta que um App não acessa pela API REST projetos de uma conta pessoal: o quadro de uma continua por token clássico.
