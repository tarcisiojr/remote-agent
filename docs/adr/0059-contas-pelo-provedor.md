# 0059 — Contas criadas e desligadas pelo provedor de login

- **Status:** Aceito. O [ADR 0063](0063-grupos-por-scim.md) acrescenta os grupos, que ficaram fora daqui
- **Data:** 2026-12-23

## Contexto

A plataforma só fala com o provedor de login quando alguém entra. Quem é desligado da empresa continua com o login, os tokens de API e os agendamentos até o prazo acabar ou alguém bloqueá-lo à mão. O padrão para o provedor avisar é o SCIM 2.0 (RFC 7643 e 7644).

O SCIM manda pessoas que podem nunca ter entrado, com um identificador que ele escolhe. Dizer de quem é a conta é a parte perigosa: por e-mail, quem controla um provedor tomaria ou bloquearia contas de outro.

## Decisão

- **O login prova de quem é a conta.** O provedor manda o `externalId`; o login traz o mesmo valor num campo do ID token, `sub` se ninguém escolher outro. Só a igualdade dos dois, no mesmo provedor, liga uma pessoa a uma conta. Campos que a pessoa pode mudar, como o e-mail, são recusados. Com dois candidatos, nenhuma conta é ligada; com uma já ligada, a segunda não é. Nos dois casos, quem administra é avisado, e os logins delas deixam de valer se o provedor desligar quem tem o identificador.
- **O SCIM não cria contas nem dá papéis.** Quem ele manda espera o primeiro login. Se o provedor a desligou antes, esse login é recusado.
- **Desligar alguém sem conta achada não passa em silêncio.** O provedor recebe sucesso, porque o pedido dele está guardado e vai valer no login. Mas nenhuma conta foi bloqueada, e isso vai para a auditoria e para a tela. Se uma conta ativa do mesmo provedor tem aquele e-mail, ou se há um conflito, quem administra é avisado. O e-mail serve só para avisar: nunca bloqueia.
- **O bloqueio tem dois donos:** a administração e o provedor. A pessoa entra só se nenhum dos dois a bloqueia, e cada um só desfaz o seu. Sem isso, a sincronização do provedor liberaria quem a administração bloqueou.
- **Desligar é o bloqueio que já existia**, e apaga também os logins e os tokens de API, na mesma transação. O que está aberto cai em seguida, e cada repetição do provedor refaz essa parte: uma falha no meio se corrige sozinha. As sandboxes e os recursos ficam.
- **Um freio por provedor**, de 10 desligamentos por hora de fábrica. O excedente recebe 429 e nada muda, então o provedor tenta de novo. Só contam contas que estavam ativas, e religar não devolve a cota: senão, quem tem o token desligaria todo mundo aos poucos. O login que descobre um desligamento antigo não a gasta.
- **O último administrador que consegue entrar não é desligado:** o provedor recebe 409, e quem administra é avisado.
- **Cada assunto tem o seu aviso**, um por hora: um problema de rotina não esconde o do freio. As recusas do freio e do último administrador vão sempre para a auditoria, no máximo uma linha igual por minuto.
- **O SCIM parado avisa sozinho.** Sem token que valha, ou com outro endereço, o provedor não chama, e a falta de avisos parece normal. Uma rotina da plataforma avisa quem administra 7 dias antes de o último token vencer, quando nenhum vale e quando o SCIM para, e lembra a cada semana.
- **Um token só para o SCIM**, por provedor, com prefixo próprio. As rotas dele ignoram o cookie e os tokens de API, e as outras ignoram o dele. Dois valem ao mesmo tempo, por até 7 dias, para trocar sem parar.
- **O endereço é um só**, `/api/scim/v2`, fora de `/api/v1`: o formato é do padrão, e o token diz qual é o provedor.
- **Outro endereço (issuer) para tudo**, como nos grupos ([ADR 0053](0053-grupos-do-login-ligados-a-times.md)). Conferir e salvar apaga o que o servidor anterior mandou. Desligar o provedor de login não para o SCIM: quem sai precisa continuar saindo.
- **O que não é suportado é recusado**, no formato do padrão. Os campos conhecidos que a plataforma não guarda, como cargo e telefone, são aceitos e não voltam na resposta, que mostra só o que ficou.
- **Um backup restaurado bloqueia todas as pessoas mandadas**, até o provedor as reenviar ou elas entrarem por ele. A cópia não sabe quem saiu depois.

## Alternativas consideradas

- **Criar a conta quando o provedor a manda:** o `externalId` pode não ser o `sub`, e a pessoa acabaria com duas contas. Ninguém precisa da conta antes de entrar.
- **Casar por e-mail:** é o que os provedores sugerem, e deixa um provedor alcançar as contas de outro.
- **Bloquear também a conta de mesmo e-mail em outro login:** pelo mesmo motivo, não. A tela as mostra, e uma pessoa decide.
- **Pôr os desligamentos em massa numa fila à espera de aprovação:** o provedor acharia que deu certo. Com a recusa, ele mostra o erro e tenta de novo.
- **Já receber os grupos:** as ligações com times valem no login ([ADR 0053](0053-grupos-do-login-ligados-a-times.md)). Com duas fontes, é preciso escolher uma por provedor e reaplicar as regras a cada aviso. Fica para outra entrega, e o serviço não anuncia `Groups`.

## Consequências

- O provedor precisa mandar como `externalId` um valor que também vai no ID token. Em alguns, isso pede um ajuste no mapeamento.
- Enquanto a pessoa não entra pela primeira vez depois de ligar um campo que não é o `sub`, a plataforma não sabe qual é a conta dela, e o provedor não a desliga. A tela mostra quem está assim, e um desligamento nessa hora avisa quem administra.
- Quem o provedor apagou sem nunca ter entrado é lembrado por um ano, até 10 mil pessoas por provedor. Depois disso, o login dela volta a depender só do provedor.
- Num desligamento em massa de verdade, alguém aumenta o freio ou espera.
