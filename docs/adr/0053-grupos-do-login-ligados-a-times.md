# 0053 — Grupos do provedor de login ligados a times

- **Status:** Aceito. O [ADR 0063](0063-grupos-por-scim.md) acrescenta os grupos por SCIM, que valem sem esperar o login
- **Data:** 2026-12-23

## Contexto

Os membros dos times são geridos na plataforma ([ADR 0011](0011-times-e-autorizacao-central.md)). Numa empresa, essa lista já existe no provedor de login, e mantê-la em dois lugares faz com que quem mudou de área continue no time antigo.

O ID token pode trazer os grupos da pessoa, mas cada provedor usa um nome de campo e um formato. E a falta do campo é ambígua: pode ser alguém sem grupo ou um client mal configurado.

## Decisão

- **O campo e as ligações são de cada provedor.** De fábrica não há campo, e nada muda. As ligações do SSO da instalação, que não está no banco, ficam ao lado das outras com a chave `sso`.
- **A pessoa é o par provedor e `sub`.** Nada é casado por e-mail, e um grupo só vale no provedor em que foi ligado. As regras guardam o endereço (issuer) para o qual foram feitas, e só valem enquanto ele for o do provedor, seja o SSO da instalação ou um cadastrado. Uma comparação a cada leitura vale também para o SSO, que muda sem a plataforma ver, e não depende de alguém lembrar de parar os grupos.
- **Vale a cada login, antes de a sessão existir.** Se tirar alguém de um time falhar, a pessoa não entra ainda com ele.
- **Quem veio do grupo é marcado, e o grupo só mexe em quem marcou.** Incluir à mão continua possível e nunca é desfeito por um login.
- **Quem veio do grupo não muda à mão enquanto o grupo responde por ela.** Senão o próximo login desfaria a mudança em silêncio. Quando ninguém mais responde por ela (ligação desfeita, provedor desligado, último login sem os grupos), a tela a libera.
- **Mudar o papel à mão não solta a pessoa do grupo.** O próximo login que trouxer os grupos volta a mandar. Senão, quem é maintainer e está sem confirmação gravaria o próprio papel de novo e ficaria no time para sempre.
- **Ausente ou ilegível não é "nenhum grupo".** Ninguém entra nem sai, e quem administra é avisado. Só uma lista de textos vale: aceitar um texto solto, ou pular itens estranhos, tiraria pessoas de times por engano.
- **O login termina o que começou.** As mudanças de time e a auditoria delas não dependem de a pessoa esperar a resposta: derrubar a conexão não esconde uma saída.
- **O escopo `groups` só é pedido a quem o anuncia**, e só com o campo preenchido: um escopo desconhecido faz alguns provedores recusarem o login.
- **Administrador por grupo é outra opção, desligada.** Ligar um grupo a um time não pode dar a plataforma a ninguém. O último administrador ativo segue protegido.
- **A saída usa o caminho de quem é tirado à mão**, com os mesmos efeitos sobre sandboxes, gatilhos, convites e trabalhos passados.
- **Um backup restaurado traz os grupos parados**, com as ligações para conferir.

## Alternativas consideradas

- **Criar um time para cada grupo:** a lista de times viraria a do diretório, com centenas de grupos sem relação com código.
- **Buscar os grupos na API do provedor:** cada um tem a sua, e a plataforma guardaria mais uma credencial. Os grupos por `userinfo` e os campos aninhados ficam para quando alguém precisar.
- **Tratar o campo ausente como lista vazia:** um erro de configuração no provedor esvaziaria todos os times ao longo do dia.
- **O grupo tomar conta de quem foi incluído à mão:** quem administra perderia a exceção que fez de propósito.

## Consequências

- Entre um login e outro, nada muda: a demora máxima é a validade do login. Ser avisada pelo provedor na hora é o papel do SCIM, que por ora só leva as pessoas ([ADR 0059](0059-contas-pelo-provedor.md)).
- Um provedor que omite o campo de quem não tem grupo nenhum não tira a pessoa do último time. A documentação diz como contornar.
- A confiança no campo é do provedor: se a pessoa puder editá-lo lá, escolhe os próprios times.
