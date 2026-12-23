# Grupos do login e times

Os grupos que o provedor de login informa colocam cada pessoa nos times certos, com o papel certo, e a tiram quando ela deixa o grupo. Serve para o SSO da instalação e para qualquer provedor OpenID Connect cadastrado. O login com senha e o Google não informam grupos.

De fábrica, nenhum provedor usa grupos.

## Ligar

Em **Configurações → Acesso**, em **Grupos e times**, quem administra edita o provedor e informa:

| Campo | O que é |
|---|---|
| Campo do token com os grupos | O nome exato do campo, como `groups`, no primeiro nível do **ID token**. Vazio, os grupos não valem |
| Ligações | Que grupo entra em que time, como membro ou maintainer. O nome do grupo é o que o provedor envia, com barras, maiúsculas e o que mais ele tiver: alguns mandam `/dados/web`; outros, um identificador |
| Um grupo dá acesso de administrador | Vem desligado. Ver [abaixo](#administrador-por-grupo) |

No provedor, faça o campo sair no ID token do client da plataforma, como uma lista de textos. Teste com a sua conta: saia, entre e veja o time em **Configurações → Times**.

> **Use um campo que só quem administra o provedor muda.** Se a pessoa puder editá-lo no próprio perfil, ela escolhe os times em que entra.

## O que acontece a cada login

- **Quem está num grupo ligado entra no time.** Com dois grupos no mesmo time, vale o papel maior.
- **Quem deixou o grupo sai do time**, como se alguém a tirasse: o que é dela e estava no time volta a ser só dela.
- **Quem foi incluído à mão não muda.** O grupo não a tira nem troca o papel dela.
- **Quem entrou pelo grupo não muda à mão.** A tela mostra **pelo grupo**, sem os botões, e a API recusa: para mudar, mude o grupo no provedor.
- **Cada provedor só vale para as ligações dele.** Um grupo de mesmo nome em outro provedor não dá nada.

Nada muda entre um login e outro. Quem perdeu o grupo continua no time até entrar de novo, e isso pode levar toda a [validade do login](login.md#os-prazos). Para cortar na hora, bloqueie a pessoa ou encerre os logins dela.

## Quando os grupos não vêm

Um campo que falta, ou que não é uma lista de textos, **não** quer dizer "nenhum grupo": ninguém entra nem sai de time, e o login segue. A tela mostra o motivo no provedor, a auditoria registra cada caso (`login.groups_unread`) e quem administra é avisado, no máximo uma vez por dia por provedor.

- **Alguns provedores omitem o campo de quem não está em grupo nenhum.** Quem sai do último grupo continua então nos times dele. Configure-o para enviar a lista vazia, se der, ou mantenha um grupo que todos têm.
- **Com grupos demais, alguns enviam um link no lugar da lista.** Limite no provedor os grupos que vão para este client.

Enquanto o último login não confirmou o grupo, a pessoa aparece como **pelo grupo, sem confirmação**, e pode ser tirada do time à mão. O mesmo vale quando a ligação é desfeita, o provedor é desligado ou o campo fica vazio: ninguém sai do time sozinho por isso. Mudar o papel de alguém assim à mão faz dela uma pessoa incluída à mão.

## Administrador por grupo

Quem está no grupo escolhido administra a plataforma inteira. Por isso é uma opção à parte, e o time ligado a um grupo não a dá.

- **O papel é refeito a cada login por aquele provedor.** Quem está fora do grupo vira desenvolvedor, também quem era auditor ou foi feito administrador à mão. O papel de administrador configurado no provedor continua valendo ao lado do grupo.
- **O último administrador ativo não é rebaixado**, e isso vai para a auditoria (`person.last_admin`).
- **Sem o campo no token, o papel fica como está.**
- **Desligar a opção não rebaixa quem já é administrador:** mude o papel em **Pessoas**.

## Trocar o provedor e restaurar um backup

- **Trocar o endereço (issuer) de um provedor para os grupos:** as ligações ficam, e nada vale até alguém preencher o campo de novo. Um grupo de mesmo nome em outro servidor é de outras pessoas.
- **Remover o provedor** apaga as ligações. As pessoas ficam nos times até alguém as tirar.
- **Restaurar um [backup](backup.md)** também esvazia o campo e o grupo de administradores: uma ligação pode ter sido desfeita depois da cópia. Confira cada uma antes de religar.

Na auditoria, `login.groups_update` diz o que mudou nas ligações, e as entradas e saídas de time são da **Plataforma**, com "pelo grupo do provedor de login". Pela API: [`/access/groups/{provider}`](../development/api-rest.md).

O porquê do desenho está no [ADR 0053](../adr/0053-grupos-do-login-ligados-a-times.md).
