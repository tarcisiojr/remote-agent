# 0060 — Conversar com a sessão pelo chat

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O aviso de que um agente espera por alguém já chegava ao Google Chat, por um webhook que só leva mensagens numa direção. Para responder, a pessoa precisava abrir a plataforma. Receber texto de fora e entregá-lo a um agente que roda comandos abre três riscos: alguém se passar pelo serviço de chat, alguém se passar pela pessoa, e um texto do chat responder a um pedido de permissão aberto no terminal.

## Decisão

**Um domínio comum e um adaptador por serviço.** O pacote `chat` cuida de contas, fios, comandos e entregas. Cada serviço implementa `chat.Provider`: conferir os segredos, ler um pedido assinado e mandar uma mensagem. Entram `slack` e `googlechat`. O Teams cabe no mesmo contrato e fica para depois.

**Só na mensagem direta com o app.** Um fio num espaço mostraria a sessão a quem está nele, e quem entrasse depois leria o que já passou. Num espaço, o app só diz que não conversa ali.

**A conta se liga por um código que a plataforma gera.** Ele tem 10 caracteres sorteados, vale 10 minutos e uma vez, e só o hash dele é guardado. A pessoa o manda ao app; a assinatura do serviço prova de que conta ele veio. O e-mail que o chat informa não é usado para nada. A confirmação diz a quem a conversa passou a pertencer, para quem foi enganado perceber. A pessoa é avisada de cada conta ligada, e a tela mostra o identificador dela.

**A mensagem vale com o que a pessoa pode agora.** Cada uma confere de novo a conta, o acesso, o dono da sandbox e a regra. Só o dono conversa com a sessão dele.

**A conta ligada segue as regras de um token de API**, porque também age sem o login. A senha redefinida e o corte pelo SCIM a desfazem; ao trocar a própria senha, a pessoa escolhe. Quem usa um provedor de login precisa ter entrado há pouco, no mesmo prazo dos tokens (`loginDays`), mesmo com eles desligados: um prazo só, porque a pergunta é a mesma, se a pessoa ainda está na organização.

**O texto passa pelo caminho das sugestões aceitas** ([ADR 0025](0025-sugerir-na-sessao.md)): uma linha, sem caracteres de controle, com "Mensagem pelo Slack:" na frente, e só digitada com o agente pronto. Com um pedido de permissão aberto, um rascunho na linha ou um agente que não informa o estado, nada é digitado, e o fio diz por quê. Quem confere por último é a sandbox, no instante de digitar.

**Ocupado não vira fila.** Uma mensagem guardada chegaria depois, num momento que a pessoa não vê, talvez diante de outra pergunta. Ela é avisada de que não chegou e manda de novo.

**O conteúdo só sai se a organização deixar**, com `sharing.chatContent`, desligado de fábrica, que o time só pode desligar. Sem a regra, vai o aviso com o link e o nome que a pessoa deu à sandbox, e nada entra. O assunto que o agente escolhe não vai. A regra vale também para o webhook pessoal do Google Chat, que antes levava o pedido do agente. Nenhum aviso leva o título que o agente deu à sandbox ou ao MR.

**Responde ao serviço logo e trabalha depois.** O pedido é guardado, sem o texto, antes da resposta. Isso recusa a entrega repetida e permite dizer no fio que uma mensagem se perdeu, se a plataforma cair no meio.

**O que o agente respondeu vem do adaptador do client**, que hoje é o do Claude Code, pelos avisos de fim de turno. Dos outros vai só o que eles informarem, e o fio diz quando não há o que mostrar.

## Alternativas consideradas

- **Achar a pessoa pelo e-mail do perfil:** em alguns serviços, quem administra a organização do chat muda o e-mail de alguém e passaria a ser essa pessoa aqui.
- **Fio privado num espaço:** nem todo serviço tem, e quem administra o espaço pode ler.
- **Aprovar permissões pelo chat:** quem lê num celular não vê o que vai rodar. Um engano aprova um comando.
- **Conexão aberta pelo control plane (Socket Mode, Pub/Sub):** dispensa o endereço público, mas troca a assinatura por uma credencial a mais e muda a cada serviço. Pode entrar depois, num adaptador.
- **Bibliotecas oficiais dos serviços:** grandes para as três chamadas que se usam.

## Consequências

- O control plane precisa receber pedidos do serviço de chat no endereço dos webhooks (`CP_HOOK_BASE_URL`).
- Com a regra ligada, trechos da conversa ficam guardados no serviço de chat, pelo prazo dele.
- Quem toma a conta de chat de alguém conversa com os agentes dessa pessoa até ela desligar a conta.
- O token do Google prova quem mandou e para onde, mas não assina o corpo. A proteção do texto no caminho é o TLS.
- O token do Google também não diz de que app veio: outro app, apontado para o mesmo endereço, passa na conferência. Ele não alcança uma sessão sozinho, porque a mensagem ainda precisa vir de uma conta ligada, e o fio, da conversa dela. A alternativa, o público pelo número do projeto, usa outro emissor e outras chaves, e fica para quando houver com o que testar.
- Restaurar um backup apaga os canais e as contas ligadas: uma ligação desfeita depois da cópia voltaria a valer.
- Os adaptadores foram testados com serviços simulados, escritos a partir da documentação.
