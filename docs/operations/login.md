# Login no navegador

Por quanto tempo um login vale, onde cada pessoa está conectada e o que acontece quando ele acaba. As formas de entrar ficam em **Configurações → Acesso**.

## Os prazos

Quem administra os muda em **Configurações → Segurança**, em **Login no navegador**. Valem para todos: um time não tem prazo próprio.

| Regra | Campo em `policy` | Valores | De fábrica |
|---|---|---|---|
| Validade do login | `login.maxSeconds` | 1 hora a 30 dias, em segundos | 12 horas |
| Tempo sem uso | `login.idleSeconds` | 5 minutos a 30 dias, em segundos; `0` não limita | sem limite |

No mesmo lugar, a organização pode exigir o [segundo fator](segundo-fator.md) de quem entra com senha.

- **Diminuir vale na hora, também para quem já entrou.** Aumentar só vale para os próximos logins.
- **"Sem uso" conta a pessoa:** digitar, clicar, tocar ou rolar na plataforma, inclusive no terminal. Não contam a tela que se atualiza sozinha, o terminal que só recebe texto, o movimento do mouse nem o uso de um [preview](politicas-de-seguranca.md#docker-preview-navegador-e-variáveis): quem passa o tempo só nele precisa voltar à plataforma antes do prazo.
- O perfil **Restrito** traz 8 horas e 30 minutos sem uso, e mantém um prazo menor que a organização já tenha escolhido.

### Antes de aumentar a validade

- **O papel, os [times por grupo](grupos-do-login.md) e o acesso vêm do provedor só na entrada.** Quem saiu da empresa, ou perdeu o papel ou o grupo lá, continua com o de antes até entrar de novo. Com 30 dias de validade, pode ser um mês: bloqueie a pessoa em **Configurações → Acesso**, ou deixe o provedor [avisar por SCIM](contas-pelo-provedor.md) quem saiu da empresa ou de um grupo.
- **Os [tokens de API](../development/api-tokens.md) têm validade própria, mas contam a última entrada.** Os de quem usa um provedor param 30 dias depois dela, ou no prazo da organização, e continuar conectado não conta como entrar. O mesmo prazo vale para a [conversa pelo chat](conversa-pelo-chat.md). Se o login durar esse prazo ou mais, os dois param com a pessoa ainda na plataforma: é preciso sair e entrar de novo. A tela avisa quando os dois prazos se encontram.

## Quando o login acaba

- **A tela avisa antes:** 5 minutos, ou um terço do tempo sem uso, se for menos. O que você estiver escrevendo num formulário se perde quando o login acaba.
- **Entrar de novo pelo aviso não perde nada.** O login aparece por cima da tela, e os terminais e previews continuam abertos. O provedor abre em outra aba: depois de entrar, volte à primeira.
- **O que roda continua.** O agente, o terminal e a sessão ficam na sandbox.
- **O que está aberto fecha:** terminal, preview e sessão compartilhada, em até 30 segundos. Quando alguém encerra o login, é na hora.
- **Depois de entrar de novo**, a pessoa volta à mesma sessão ou às configurações.

## Onde você está conectado

Em **Configurações → Logins**, cada pessoa vê os navegadores em que entrou e sai de um, dos outros ou de todos. De cada um, a plataforma guarda só:

- o nome do navegador e do sistema, como "Chrome no macOS";
- quando a pessoa entrou e quando usou por último;
- até quando vale.

Não guarda o endereço IP, a localização nem o texto completo com que o navegador se identifica. O registro some quando o login acaba.

## Encerrar os logins de alguém

Em **Configurações → Acesso**, o botão de encerrar os logins tira a pessoa de todos os navegadores na hora. Quem administra não vê quais eram. Ela **pode entrar de novo**, e os tokens de API e as contas de chat dela continuam: para impedir tudo, use **Bloquear**.

Quem perdeu o celular precisa de outra ação, na mesma lista: [zerar o segundo fator](segundo-fator.md#perdeu-o-celular).

Na auditoria: `auth.login` para cada entrada, `auth.logout_place` quando a pessoa encerra pela lista e `person.logins_end` quando a administração encerra.

## Sair e o provedor de login

| Como a pessoa entrou | O que **Sair** faz |
|---|---|
| E-mail e senha | Encerra o login na plataforma |
| SSO da instalação | Encerra o login na plataforma e, se o provedor publica um `end_session_endpoint`, leva a pessoa até lá para sair dele também |
| Google e outros provedores cadastrados | Encerra só na plataforma. A pessoa continua no provedor, e entrar de novo pode não pedir a senha |

**Sair de todos os navegadores** faz o mesmo no navegador em que você está. Nos outros, a sessão do provedor continua.

**Um prazo que vence, ou um login encerrado de outro lugar, não sai do provedor.** Se a sessão de lá ainda vale, a pessoa entra de novo sem digitar a senha. Num computador que não é seu, use **Sair** e feche a sessão do provedor. Para exigir a senha a cada vez, encurte a sessão no próprio provedor.

A plataforma também não é avisada quando a pessoa sai do provedor. Quando ela é desligada lá, só se o provedor avisar [por SCIM](contas-pelo-provedor.md); senão, bloqueie-a em **Configurações → Acesso**.

O porquê do desenho está no [ADR 0045](../adr/0045-login-no-navegador.md).
