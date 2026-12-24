# Contas pelo provedor de login (SCIM)

O provedor de login avisa a plataforma quando alguém entra, muda ou sai da empresa. Quem é desligado lá perde o acesso aqui na hora, sem esperar o login vencer. Serve para o SSO da instalação e para qualquer provedor cadastrado que fale SCIM 2.0.

De fábrica, vem desligado. Foi testado com um provedor simulado: comece por uma pessoa de teste.

## Ligar

1. Em **Configurações → Acesso**, em **Contas pelo provedor (SCIM)**, edite o provedor e ligue.
2. Confira o **campo do token de login**. O provedor manda cada pessoa com um identificador, o `externalId`, e o login dela precisa trazer **o mesmo valor** nesse campo do ID token. De fábrica é o `sub`.
3. Crie o token. Ele aparece **uma vez**.
4. No provedor, cole o endereço (`https://<sua plataforma>/api/scim/v2`) e o token, com autenticação por *bearer token*.
5. Mapeie o `externalId` para o identificador do passo 2 e mande uma pessoa de teste. Desligue-a no provedor e veja se ela perde o acesso.

> **O campo precisa ser fixo e só do provedor.** Se a pessoa puder mudá-lo, ela se passa por outra. Por isso a plataforma recusa e-mail, nome de usuário, nome e telefone.

A plataforma precisa ser alcançada pelo provedor, com HTTPS. Se ele está na internet e ela não, publique só o caminho `/api/scim/v2/`.

## O que o provedor faz

| No provedor | Aqui |
|---|---|
| Inclui uma pessoa | Ela fica à espera do primeiro login, que cria a conta. Se já entrou, a conta é achada pelo identificador |
| Muda nome ou e-mail | Muda só o que a tela mostra do provedor. O nome e o e-mail da conta continuam vindo do login |
| Desativa ou apaga | [Bloqueia na hora](#quando-alguém-é-desligado) |
| Reativa, ou inclui de novo | Devolve o acesso, mas não o que foi encerrado |

- **Os grupos só valem onde você os ligar.** O provedor também pode mandar [grupos](#grupos), e nenhum dá um time ou um papel até alguém o escolher.
- **Ele só alcança as contas dele.** Uma conta com senha, ou de outro provedor, não muda, mesmo com o e-mail igual.
- **Quem ele não mandou continua como está**, e ele não a desliga. A tela mostra quem é.

## Quando alguém é desligado

- Os logins no navegador e os tokens de API são apagados, e as contas de chat, desligadas.
- Os terminais, os previews, os convites e o controle de sessão caem.
- Os gatilhos e agendamentos dela param de acionar agentes.
- **As sandboxes, os blueprints e o resto ficam**, para alguém do time continuar.

Só o provedor desfaz esse bloqueio: reative a pessoa nele. Enquanto ela está bloqueada, o papel ainda pode ser mudado à mão. O contrário também vale: quem a administração bloqueou continua bloqueada, mesmo que o provedor a reative.

**Se a plataforma não sabe qual é a conta, nada é bloqueado.** Acontece com quem ainda não entrou depois de o SCIM ser ligado com um campo que não é o `sub`, e quando mais de uma conta tem o identificador. O provedor não vê erro. Aqui, o desligamento vai para a auditoria e para a tela, e quem administra recebe um aviso se há uma conta ativa daquele provedor com o mesmo e-mail, ou se há conflito. Bloqueie-a em **Pessoas**. Quem está assim e entra depois é recusada.

**Outra conta da mesma pessoa continua ativa.** Se quem saiu também entra com senha ou por outro provedor, a plataforma não sabe que é a mesma pessoa: só o e-mail coincide. Quem administra recebe um aviso, e a tela lista essas contas. Confira e bloqueie à mão.

## O freio

De fábrica, um provedor desliga até **10 pessoas por hora**. Serve para um erro nele, como um filtro errado, não tirar todo mundo de uma vez. Do limite em diante, o provedor recebe um erro (429), a pessoa continua com acesso e quem administra é avisado. O provedor costuma tentar de novo sozinho. Religar alguém não devolve a cota da hora.

Num desligamento grande de verdade, aumente o limite antes, em **Desligamentos por hora**. Zero não limita.

O último administrador que consegue entrar também não é desligado: o provedor recebe um erro (409). Dê o papel a outra pessoa e tente de novo.

## Grupos

O provedor também manda os grupos, e uma mudança neles vale na hora: quem entra no grupo ganha o time, e quem sai perde o time e o que vinha dele, como se alguém a tirasse à mão. As sandboxes dela ficam.

1. No provedor, inclua no envio por SCIM **os grupos e as pessoas deles**. Mande só os que vai usar.
2. Em **Configurações → Acesso → Grupos e times**, veja se eles chegaram, em **Grupos recebidos**.
3. Edite o provedor, escolha **Do provedor, por SCIM** em **De onde vêm os grupos**, e ligue cada grupo a um time.
4. Tire uma pessoa de teste do grupo, no provedor, e veja se ela sai do time.

As regras das ligações estão em [grupos do login e times](grupos-do-login.md#na-hora-por-scim).

**Quem está no grupo e não entra no time** aparece em **Grupos recebidos**, com o motivo:

| Motivo | O que acontece |
|---|---|
| Não é uma pessoa que este provedor mandou | Fica de fora. Pode ser alguém que ainda vai chegar, de outro provedor, ou um grupo dentro do grupo, que não é suportado |
| Ainda sem conta | Entra no time no primeiro login |
| Desligada | Não entra. Religada, entra |
| Com mais de uma conta | Não entra, até você [resolver](#o-que-a-tela-mostra) |

**O freio dos grupos** é outro: de fábrica, os grupos de um provedor tiram até **10 pessoas por hora** de times. O aviso que passaria disso é recusado inteiro (429), ninguém sai, e quem administra é avisado. Serve para um grupo esvaziado por engano. Antes de uma mudança grande, aumente **Saídas de time por hora**; zero não limita.

Uma mudança de milhares de pessoas leva alguns minutos, uma por vez, primeiro quem sai. Ela não segura os logins, e continua sozinha se a plataforma reiniciar no meio.

## Trocar o token

1. Crie outro. O anterior ainda vale por até **7 dias**.
2. Troque no provedor e veja, na tela, o token novo aparecer como usado.
3. Revogue o anterior.

Um token com validade precisa ser trocado antes de vencer: sem ele, o provedor não consegue avisar quem saiu. Quem administra recebe um aviso **7 dias antes** de o último vencer e outro quando nenhum vale mais, repetido a cada semana. O mesmo acontece se o SCIM parar porque o endereço do provedor mudou.

Só dois valem ao mesmo tempo. Se um vazou, revogue-o na hora: quem o tem pode bloquear pessoas daquele provedor, dentro do freio, religar quem ele desligou, mudar quem está nos grupos ligados a times e ler os nomes e e-mails que o provedor mandou. Se um grupo dá o papel de administrador, ele o dá a quem quiser entre as pessoas daquele provedor. Não entra na plataforma com ele.

## O que a tela mostra

| Situação | O que quer dizer |
|---|---|
| Ainda não entrou | O provedor a mandou, e nenhum login trouxe o identificador dela. Se ela já usa a plataforma, confira se o campo do token de login e o `externalId` são o mesmo valor |
| Desligada no provedor, conta não achada | O provedor a desligou, e nenhuma conta foi bloqueada. Primeiro vêm as que têm uma conta ativa com o mesmo e-mail: se for a mesma pessoa, bloqueie-a em **Pessoas**. Se ela não tem conta, não há o que fazer: o login dela será recusado |
| Mais de uma conta | Duas ou mais contas têm o mesmo identificador, e o provedor não alcança todas: só a que já estava ligada, se havia uma. O campo escolhido não serve para identificar pessoas |
| Veio de um backup | [Espera](#restaurar-um-backup) o provedor mandá-la de novo |
| O provedor não a mandou | Entra por este provedor, mas ele não vai desligá-la. Inclua-a no provedor, ou bloqueie à mão |
| Outra conta ainda ativa | O provedor desligou alguém com este e-mail, e esta conta é de outro login |

A tela mostra também a data do último aviso, o motivo da última recusa e se falta um token que valha. Com o SCIM desligado ou parado, os tokens que sobraram continuam ali, para revogar.

## Mudar, desligar e remover

- **Trocar o endereço (issuer) do provedor** para o SCIM: o identificador pode ser de outras pessoas. Salvar de novo apaga as pessoas, os grupos e os tokens do anterior, e as ligações esperam você escolher os grupos novos. Quem ele tinha bloqueado continua bloqueada, e agora a administração pode liberá-la.
- **Trocar o campo do token de login** esquece os identificadores já vistos: cada pessoa ainda não ligada espera o próximo login.
- **Desligar o SCIM** mantém os bloqueios e deixa a administração desfazê-los. Se os grupos vinham dele, param: quem está nos times fica e pode ser tirado à mão.
- **Desligar o provedor de login** não para o SCIM: quem sai continua saindo.
- **Remover o provedor** apaga tudo do SCIM dele. Os bloqueios ficam, e a administração pode desfazê-los.

## Restaurar um backup

A cópia não sabe quem foi desligado depois dela. Por isso, a [restauração](backup.md) apaga os tokens e **bloqueia todas as pessoas que o provedor tinha mandado**. Os agendamentos e gatilhos delas também esperam.

1. Entre na plataforma. Quem entra pelo provedor é liberado na hora, porque o login prova que ele ainda a aceita.
2. Em **Configurações → Acesso**, crie outro token e cole-o no provedor.
3. No provedor, reinicie a sincronização para ele mandar **todas** as pessoas, e não só o que mudou.
4. Veja se sobrou alguém em **Veio de um backup**.
5. Se os grupos vinham do SCIM, a restauração os esqueceu e **tirou dos times quem estava por eles**: um deles pode ter perdido o grupo depois da cópia. Quem administrava só por um grupo vira desenvolvedor, a não ser que ninguém mais consiga entrar para administrar. Quando o provedor os mandar de novo, volte a escolher a origem e cada grupo em **Grupos e times**.

Se a cópia foi para um ambiente com outro provedor, desligue o SCIM e libere cada pessoa à mão. Se nenhum administrador consegue entrar, veja o [passo no banco](../architecture/04-seguranca.md#papéis-e-times).

## O que o serviço aceita

Para quem configura o provedor ou lê os erros dele:

- `Users`: criar, ler, trocar (`PUT`), mudar (`PATCH` com `add`, `replace` e `remove`) e apagar.
- `Groups`: o mesmo, com `displayName` obrigatório, `externalId` e `members`. A lista de grupos não traz os membros; a leitura de um traz, ou não, com `excludedAttributes=members`. Um `PUT` sem `members` deixa os que estão. O `PATCH` responde 204. Só há um grupo com cada nome.
- `ServiceProviderConfig`, `ResourceTypes` e `Schemas` descrevem o serviço.
- Guarda `userName`, `externalId`, `active`, `displayName`, `name` e o e-mail principal. `userName` e `externalId` são obrigatórios. Outros campos do padrão, como cargo, telefone e senha, e as extensões (`urn:…`) são aceitos e descartados, e a resposta não os traz.
- Busca por igualdade em `userName`, `externalId` ou `id`, e, nos grupos, em `displayName`, `externalId` ou `id`, com `startIndex` e `count`, até 100 por página. Outros filtros são recusados (`invalidFilter`).
- Não há grupos dentro de grupos, busca por membro, `Bulk`, `/Me`, ordenação nem `ETag`.
- Limites: 256 KB por pedido (2 MB nos grupos), 25 pedidos por segundo com folga de 100, e 100 mil pessoas e mil grupos por provedor. Um grupo tem até 5 mil membros, e um `PATCH`, até mil operações. Quem ele apagou sem nunca ter entrado é lembrado por um ano, até 10 mil.

Na auditoria, as ações começam com `directory.`, e o autor é **SCIM de** e o nome do provedor. Pela API: [`/access/scim/{provider}`](../development/api-rest.md).

O porquê do desenho está no [ADR 0059](../adr/0059-contas-pelo-provedor.md) e, para os grupos, no [ADR 0063](../adr/0063-grupos-por-scim.md).
