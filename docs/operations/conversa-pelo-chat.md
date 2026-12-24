# Conversar com a sessão pelo chat

Quando um agente precisa de você, a plataforma abre um fio na sua conversa direta com o app, no **Slack** ou no **Google Chat**. Se a organização permitir, o que você responde no fio vai para aquela sessão, e a resposta do agente volta nele.

Tudo vem desligado. Quem administra liga o canal, e cada pessoa liga a própria conta.

> **Ainda não foi testado com o Slack e o Google Chat de verdade.** Os testes usam serviços simulados, escritos a partir da documentação de cada um. Comece com poucas pessoas e veja [o que conferir](#o-que-ainda-não-foi-provado).

## Usar

1. Em **Configurações → Avisos**, em **Mensagem direta no chat**, clique em **Ligar conta**.
2. No chat, abra uma mensagem direta com o app indicado e mande o código. Ele vale 10 minutos e uma vez. **Não o passe a ninguém:** quem o usar passa a receber os seus avisos.
3. O app confirma com o seu nome e e-mail.

| Você escreve | O que acontece |
|---|---|
| Uma resposta, no fio de uma sessão | Vai ao agente daquela sessão, com "Mensagem pelo Slack:" na frente. O fio diz se chegou |
| `silenciar`, no fio | Para de avisar daquela sessão. Escreva no fio para voltar |
| `sessões`, fora de um fio | Lista as suas sessões que esperam por você |

O aviso só sai se ninguém estiver com a sessão aberta. Para desfazer a ligação, use **Desligar** na mesma tela: vale na hora.

Você recebe um aviso quando uma conta é ligada à sua, se já conectou o espaço do Google Chat. A tela mostra o **ID** da conta. No Slack, compare com o do seu perfil, em **Copiar ID do membro**.

### Quando a mensagem não chega

O fio sempre diz que não chegou e por quê. Nada fica guardado para depois: mande de novo.

- **O agente pede permissão, pergunta algo na tela dele ou mostra um plano.** Isso só se responde na sessão, pelo link. Nenhum texto do chat aprova nada.
- **O agente está trabalhando**, ou há um texto por enviar na linha do terminal.
- **O agente não informa se está pronto.** Hoje, só o Claude Code informa. Com os outros, você recebe o que a sessão avisar, e a conversa é nela.
- **A sandbox não está ligada**, ou a sessão foi encerrada.
- **As regras não deixam**, ou você perdeu o acesso.
- **A mensagem tem um anexo**, passa de 2.000 caracteres, parece ter uma credencial ou passou de 10 por minuto.
- **Faz tempo demais que você não entra na plataforma**, se entra por um provedor de login: saia e entre de novo. O prazo é o mesmo dos [tokens de API](../development/api-tokens.md), 30 dias de fábrica, e quem administra o muda em **Configurações → Acesso**.

Se a resposta anterior do agente ainda não tinha ido para o fio, ela vai antes da sua mensagem. Quando isso não é possível, o fio diz para ler na sessão.

"Não sei se a mensagem chegou" quer dizer isso mesmo: confira na sessão antes de repetir, para o agente não receber o pedido duas vezes.

## Ligar o canal

O serviço precisa alcançar a plataforma por HTTPS no endereço que aparece em **Configurações → Chat**, que usa `CP_HOOK_BASE_URL`, o mesmo dos webhooks. Libere só `/api/hooks/` se a plataforma não for pública. Na saída, o control plane precisa alcançar `slack.com` ou, para o Google, `chat.googleapis.com`, `oauth2.googleapis.com` e `www.googleapis.com`.

**Guarde os segredos aqui antes de cadastrar o endereço no serviço.** O Slack testa o endereço na hora, e sem o segredo a plataforma recusa.

### Slack

1. Em [api.slack.com/apps](https://api.slack.com/apps), crie um app na sua organização.
2. Em **OAuth & Permissions**, dê ao bot `chat:write` e `im:history`.
3. Em **App Home**, ligue a aba **Messages** e deixe as pessoas escreverem nela.
4. Instale o app. Copie o token do bot (`xoxb-…`) e, em **Basic Information**, o **Signing Secret**.
5. Em **Configurações → Chat**, preencha os dois e clique em **Conferir e ligar**.
6. No Slack, em **Event Subscriptions**, cadastre o endereço que a tela mostra e assine o evento de bot `message.im`.

### Google Chat

1. Num projeto do Google Cloud, ligue a **Google Chat API** e crie uma conta de serviço, sem nenhum papel. Gere uma chave JSON dela.
2. Em **Configurações → Chat**, cole o arquivo inteiro e clique em **Conferir e ligar**.
3. Na configuração da API do Google Chat, desmarque a opção de complemento do Workspace, ligue as mensagens diretas e, em **Connection settings**, escolha **HTTP endpoint URL** com o endereço que a tela mostra.
4. Em **Authentication Audience**, escolha **HTTP endpoint URL**. Com **Project Number**, todo pedido é recusado.
5. Escolha quem vê o app na sua organização.

### Conferir

A tela mostra a última mensagem que entrou, a última que saiu e a última falha com o motivo. **Testar** confere os segredos com o serviço, sem mandar nada a ninguém. O segredo de assinatura do Slack só se prova quando o primeiro pedido chega.

Desligar para tudo e guarda as contas ligadas. Trocar os segredos pelos de outro app, ou remover o canal, desfaz todas.

## A regra do conteúdo

**Deixar conversar pelo chat** (`sharing.chatContent`), em **Configurações → Times**, vem desligada e está desligada nos dois perfis prontos. O time só pode desligá-la.

| | Desligada | Ligada |
|---|---|---|
| O aviso leva | o tipo do pedido, o nome da sessão, o link e o nome que a pessoa deu à sandbox (sem um, o repositório) | também o texto do pedido e o assunto que o agente deu à sessão |
| A resposta do agente | só o aviso de que ele respondeu | o texto, até 3.000 caracteres |
| O que a pessoa escreve no fio | não chega ao agente | chega |

Ela vale também para os avisos por webhook num espaço do Google Chat, inclusive o título do MR que o agente abre.

**Pense antes de ligar.** O que sai fica guardado no serviço de chat, fora da sua retenção, e quem administra a organização do chat pode conseguir ler. A plataforma tira do texto o que parece uma credencial, mas nenhum filtro acha todas.

## Segurança

- **Todo pedido é conferido.** Do Slack, a assinatura HMAC, com até 5 minutos de idade. Do Google, o token assinado por ele, com emissor, público e prazo. O token do Google não diz de que app veio: use o endereço só no seu. O resto recebe 401, sem explicação.
- **O token do Google não assina o texto.** Não ponha entre o Google e a plataforma um proxy em que você não confia.
- **Só mensagem direta.** Num canal ou espaço, o app só responde a quem o menciona, para dizer que não conversa ali.
- **A mensagem vale com o acesso que a pessoa tem naquele instante**, e só para as sessões dela. Bloqueada, com a senha por trocar, sem o [segundo fator](segundo-fator.md) que a organização exige ou sem um login recente no provedor, nada entra nem sai.
- **Uma senha redefinida** por quem administra, ou o corte pelo [SCIM](contas-pelo-provedor.md), desfaz as contas ligadas. Ao trocar a própria senha, a pessoa escolhe.
- **O texto do agente** vai citado, com `>` em cada linha, sem mencionar ninguém e sem esconder um link.
- **A mesma entrega não vale duas vezes.**
- **Os segredos** ficam no cofre. Não voltam para a tela nem aparecem em registros, na auditoria ou no [backup](backup.md).
- **A auditoria** guarda quem ligou o canal (`chat.channel`), quem ligou e desligou a conta (`chat.link`, `chat.unlink`), cada mensagem entregue, com a sandbox, a sessão e o canal (`chat.message`), e quem silenciou (`chat.mute`). Nunca o texto.

Se alguém perder o acesso à conta de chat, deve desligá-la em **Avisos**. Quem administra pode bloquear a pessoa, e isso também para a conversa.

## O que ainda não foi provado

Confira na primeira instalação:

- **Google Chat: a resposta no mesmo fio, em mensagem direta.** A documentação se contradiz sobre isso. Se cada resposta abrir um fio novo, a conversa continua, no fio mais recente.
- **Google Chat: o emissor e o formato do token.** Se todo pedido receber 401 com a configuração acima, abra uma issue.
- **Slack: `thread_ts` nas respostas em mensagem direta.** Sem ele, a resposta seria lida como uma mensagem fora do fio.
- **O limite de mensagens de cada serviço** com muitas pessoas. Quando ele recusa por excesso, a plataforma deixa só aquela conversa descansar, pelo tempo que ele pedir, até 5 minutos. Cada pessoa recebe até 10 avisos por minuto; os outros esperam.

## Fora desta entrega

Microsoft Teams, aprovar pedidos pelo chat, anexos, sessões de outras pessoas e abrir uma sessão pelo chat.
