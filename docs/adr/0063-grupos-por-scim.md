# 0063 — Grupos do provedor de login por SCIM

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

Os grupos do provedor já dão times, mas só no login ([ADR 0053](0053-grupos-do-login-ligados-a-times.md)): quem perde o grupo continua no time até entrar de novo. O provedor já avisa por SCIM quem entrou e quem saiu ([ADR 0059](0059-contas-pelo-provedor.md)), e o mesmo padrão leva os grupos.

Com isso, há duas fontes para a mesma pergunta. E um aviso do provedor passa a tirar gente de times sem ninguém daqui olhar.

## Decisão

- **Uma fonte por provedor**, que quem administra escolhe: o token do login ou o SCIM. Com o SCIM, o token não conta para nada, nem no login. Se os dois valessem, um token de antes devolveria o time que o provedor acabou de tirar, e nenhum lado saberia qual é o mais novo.
- **As ligações de grupo a time são as mesmas**, e quem põe e tira do time também: é o caminho de quem é tirado à mão, com os convites, sessões, previews, contas e variáveis do time. Quem foi incluído à mão não muda.
- **A ligação é ao grupo que alguém escolheu, e ao nome que viu.** Um grupo apagado e recriado com o mesmo nome é outro. Num renomeado, ninguém entra até alguém conferir; quem sai dele sai do time, e quem está fica. Quem administra é avisado nos dois casos. Uma ligação feita por nome, do tempo do login, espera a escolha e deixa o time como está.
- **O que falta fazer não fica numa fila:** é a diferença entre os grupos guardados e os times. Cada aviso, cada login e a rotina `scim` a refazem, primeiro quem sai. Se o processo para no meio, nada se perde. O banco confere de novo na hora de pôr e de tirar, para um aviso antigo não passar por cima de um novo.
- **O grupo é guardado antes de os times mudarem**, numa transação que não trava os logins nem os administradores. O pedido espera os times por até 20 segundos; o resto a rotina termina, e o provedor recebe sucesso, porque não há o que repetir.
- **Mudar uma ligação não tira ninguém na hora.** Quem ficou sem ela sai no próximo login. Um engano na tela não esvazia um time. A exceção é o grupo dos administradores: quem só tinha o papel pelo grupo anterior o perde ao salvar.
- **Um freio próprio**, de 10 pessoas por hora de fábrica. O aviso que passa dele é recusado inteiro (429), e nada muda. É separado do freio de desligamentos, para um não gastar a cota do outro. Voltar ao grupo não devolve a cota. A recusa vai para a auditoria e tem o próprio aviso.
- **O papel de administrador segue como opção à parte.** O grupo só rebaixa quem ele promoveu, para desenvolvedor, e nunca o último que consegue entrar. Enquanto ele responde pelo papel, ninguém o muda à mão; com a opção ou o SCIM desligado, volta a mandar quem administra. No SCIM, o token não dá nem tira esse papel.
- **Um membro que não se acha não derruba o pedido:** a pessoa pode chegar depois. A tela diz quem é e por quê. Quem ainda não tem conta entra no time no primeiro login; desligada ou em conflito, não entra.
- **Sem `members`, um `PUT` não esvazia o grupo.** Um campo esquecido não é um pedido para tirar todos.
- **Outro endereço (issuer) para tudo**, e conferir apaga os grupos do anterior e solta as ligações.
- **Um backup restaurado esquece os grupos e tira dos times quem estava por eles.** A cópia não sabe quem saiu depois, e o provedor não repete o que já avisou.
- **Limites:** 5 mil membros por grupo e por pedido, mil grupos por provedor, mil operações por `PATCH` e 2 MB por pedido.

## Alternativas consideradas

- **Somar as duas fontes, ou a mais recente vence:** o token não diz quando o grupo mudou, só quando a pessoa entrou.
- **Ligar pelo nome, como no login:** quem cria grupos no provedor criaria um com o nome certo e entraria no time.
- **Tirar do time quando o grupo é renomeado:** um acerto de nome derrubaria o time inteiro.
- **Recusar o pedido com um membro desconhecido:** muitos provedores mandam o grupo antes das pessoas e ficariam presos no erro.
- **Uma fila das mudanças:** mais uma coisa a guardar e a restaurar, que pode discordar dos grupos.
- **Criar times a partir dos grupos:** um time traz contas, variáveis e regras, e alguém precisa decidir isso.

## Consequências

- Quem usa o SCIM para os grupos precisa mandar também as pessoas: de quem o provedor não mandou, não se sabe o grupo, e os times dela ficam como estão.
- Depois de renomear um grupo no provedor, alguém confere a ligação aqui.
- Numa reorganização grande, alguém aumenta o freio antes ou espera.
- Não há grupos dentro de grupos, `Bulk` nem filtro por membro: o provedor precisa mandar as pessoas uma a uma.
