# Servidores MCP

Um servidor MCP dá ferramentas de fora ao agente: buscar na documentação, consultar erros, ler um painel. Cadastre-o uma vez em **Configurações → Perfis e skills → Servidores MCP**, e ele chega às sandboxes, em qualquer agente que os aceite. O porquê do desenho está no [ADR 0051](../adr/0051-servidores-mcp-pela-plataforma.md) e, para o login de cada pessoa, no [ADR 0061](../adr/0061-login-de-cada-pessoa-nos-servidores-mcp.md).

**A plataforma não entrega a credencial à sandbox.** O pedido do agente sai por ela, que acrescenta os cabeçalhos ou o token da pessoa. Se o servidor repetir um valor na resposta, ele chega ao agente como `***`. Isso não vale para valores de menos de 8 caracteres nem para um servidor que os codifique: use tokens longos e servidores em que você confia.

## O que serve hoje

| | |
|---|---|
| **Serve** | Servidor remoto por HTTPS (*Streamable HTTP*), com uma credencial fixa num cabeçalho, com o [login de cada pessoa](#login-de-cada-pessoa) (OAuth) ou sem nenhuma |
| **Ainda não** | Os que rodam por comando (*stdio*), os que só falam o SSE antigo e os que dependem de uma sessão contínua ou fazem perguntas no meio do uso |

Só as ferramentas passam: recursos e prompts do servidor ficam de fora.

O Claude Code e o OpenCode recebem os servidores, assim como os agentes cadastrados com um deles como base. A tela diz quais dos homologados não recebem.

## Quem cadastra e quem recebe

| Perfil | Quem cadastra | Vai para |
|---|---|---|
| Organização | administrador | todas as sandboxes |
| Time | administrador e maintainers | sandboxes criadas naquele time |
| Seu perfil | só você | suas sandboxes |

Quem recebe um servidor vê o nome, o endereço e os nomes dos cabeçalhos, nunca os valores. Se dois níveis têm um servidor ligado com o mesmo nome, vale o de cima, mesmo que ele não chegue a uma sandbox. A linha do outro diz isso.

Quem deixou de operar agentes ainda vê os próprios em **Seu perfil** e pode apagá-los, com a credencial.

> **Do lado do servidor, todos são a mesma conta:** a da credencial fixa. Use uma com o mínimo de acesso, de preferência só de leitura. Com o login de cada pessoa, cada uma é ela mesma.

## Cadastrar

1. **Libere o destino** em **Configurações → Rede**, se ele ainda não estiver na lista. A do time e a do blueprint também valem ([rede](rede.md)).
2. Em **Servidores MCP**, escolha **Novo servidor**. Exemplo:

   | Campo | Valor |
   |---|---|
   | Nome | `documentacao` |
   | Descrição | `Busca na documentação da Acme. Use antes de propor uma integração.` |
   | Endereço | `https://docs.example.com/mcp` |
   | Cabeçalho | `Authorization`, com o valor `Bearer <token>` |

   O agente lê a descrição: diga nela **quando** usar o servidor. O endereço não aceita parâmetros nem senha, porque aparece para quem recebe.
3. Escolha **Testar** e leia as descrições das ferramentas.
4. Se só algumas interessam, escolha **Editar** e **Preencher com as do teste**, e tire as outras. Vazio libera todas, inclusive as que o servidor criar depois.

As sandboxes que ligarem a partir daí já o recebem. Nas abertas, aparece **Há perfil novo**: aplique e abra uma sessão nova. Trocar a credencial, desligar e apagar valem na hora em todas.

Ao mudar o endereço para outro servidor, a tela pede de novo o valor de todos os cabeçalhos. A credencial guardada nunca segue para outro lugar.

Se outra pessoa mudar o servidor enquanto você o edita, a tela avisa e não salva por cima.

## Login de cada pessoa

Num servidor destes, cada pessoa entra com a própria conta, e os agentes dela agem ali em nome dela. O token fica na plataforma. Segue a especificação MCP de 2026-07-28.

> Foi testado com um servidor de login simulado, e ainda não com um de verdade. Comece por um servidor de teste.

### Preparar (quem cuida do servidor)

1. O administrador liga **Servidores MCP com o login de cada pessoa**, nas regras da organização. Vem desligado.
2. Em **Novo servidor**, escolha **A conta de cada pessoa (OAuth)** em **Credencial**. **Permissões** pode ficar vazio: a plataforma pede as que o servidor indicar.
3. Escolha **Testar**. A tela mostra em que endereço as pessoas vão entrar. **Confira-o na documentação do servidor** e escolha **Aprovar este endereço**. Antes disso, ninguém se conecta.

Se a tela mostrar **O acesso vale para**, o servidor pede um acesso mais amplo que o endereço cadastrado: ele pode valer também para outros servidores no mesmo lugar. Aprove só se confia em todos.

Se o teste disser que o servidor de login **não cadastra a plataforma sozinho**, cadastre-a lá com o endereço de retorno que aparece em **Editar** (`https://<sua plataforma>/api/auth/mcp/<id do servidor>`). Cada servidor MCP tem o seu: não o troque pelo de outro. Depois informe o **Client ID** e, se houver, o **Client secret**, que vai para o cofre.

Mudar o endereço ou o client, aprovar outro servidor de login ou apagar o servidor **desfaz as conexões de todos**, e cada pessoa é avisada. Se o servidor passar a indicar outro login, outra página ou um acesso mais amplo, ninguém novo se conecta até alguém aprovar.

Se o segredo do client vencer ou for trocado no servidor de login, quem cuida do servidor é avisado uma vez, e a tela mostra o motivo. Informe o novo em **Editar**: ninguém precisa conectar de novo. **Depois de restaurar um backup**, informe o segredo de novo: ele não volta com o backup.

**O que a aprovação não cobre.** A plataforma confere quem respondeu à autorização quando o servidor de login diz quem é, e exige isso dos que mandam a pessoa a uma página em outro endereço. Um servidor de login mal-intencionado que não diz, e cuja página leva a pessoa a um provedor legítimo, ainda pode receber um acesso desse provedor, se ele deixar qualquer um cadastrar aplicações. Por isso, aprove só um servidor de login que você conhece e, ao autorizar, confira se a página é a do endereço que a plataforma mostrou.

### Conectar

1. Abra o servidor em **Configurações → Perfis e skills**, no perfil da organização ou do time, e escolha **Conectar**.
2. A tela mostra o endereço em que você vai entrar e o que a plataforma vai pedir. Se não o reconhecer, cancele.
3. Autorize. Você volta à plataforma já conectada, e as suas sandboxes usam o servidor sem outro passo.

A autorização vale por 10 minutos, na mesma sessão do navegador.

Em **Seu perfil**, **Suas conexões a servidores MCP** reúne todas. **Desfazer conexão** apaga o token, corta o uso na hora e pede ao servidor de login que o revogue. Se ele não confirmar ou não oferecer isso, a tela diz onde revogar.

### Quando a conexão não é usada

| Situação | O que acontece |
|---|---|
| Você ainda não se conectou | O agente recebe o servidor sem ferramentas, e o texto do que fazer |
| O acesso venceu ou foi recusado | O sino avisa: **conecte de novo** |
| Outra pessoa conduz a sandbox, ou já conduziu | O seu login para nela. Numa sandbox nova, volta |
| Você passou o trabalho adiante | Vale o login de quem recebeu |
| Tarefa sem ninguém por perto | Só com o servidor liberado para isso, a sua opção **Usar a sua conta sem ninguém por perto** e as [variáveis pessoais nas tarefas](politicas-de-seguranca.md) liberadas |
| O administrador desligou a regra | Tudo para na hora. As conexões ficam, e cada pessoa pode desfazer a sua |

A plataforma renova o acesso sozinha. Um pedido recusado por falta de permissão aparece na sua conexão: conecte de novo para autorizar o que faltou.

### Na instalação

- `CP_MCP_CLIENT_METADATA=true` (`mcpServers.clientMetadata` no Helm) diz que a internet alcança `https://<sua plataforma>/api/auth/mcp/<id do servidor>/client.json`. Alguns servidores de login leem ali quem é a plataforma, sem cadastro. Vem desligado; não há segredo no documento.
- **Se há outro proxy ou Ingress na frente**, tire do registro dele tudo o que começa com `/api/auth/mcp/`: a volta traz na URL um código que vale uma vez. O nginx da interface já não o registra.
- O servidor de login também precisa ser alcançado pelo control plane. Um interno pede `CP_MCP_ALLOWED_CIDRS`.

## Tarefas sem ninguém por perto

As tarefas que começam por issue, comentário ou agendamento **não** usam um servidor, até alguém ligar **Usar sem ninguém por perto** nele. O que ele devolve é escrito por terceiros, e ali ninguém confere antes de o agente seguir. Ligue só para servidores cujo conteúdo você controla.

## Quando uma ferramenta muda

A plataforma guarda um resumo do nome, da descrição e dos parâmetros de cada ferramenta na última conferência. Se um agente encontra uma diferente, ou nova, quem salvou o servidor é avisado e a tela mostra qual. Se essa pessoa não cuida mais dele, o aviso vai aos maintainers do time ou à administração. É um aviso só, até alguém testar, e a tela aponta até 50 ferramentas. **Os agentes já recebem a versão nova:** o aviso é para você ler. Testar de novo a dá por conferida.

## Se o teste falhar

A tela dá o motivo, nunca o que o servidor respondeu. O erro da conexão ou do cofre fica no registro do control plane, com o id do servidor.

| Mensagem | O que conferir |
|---|---|
| O destino não está liberado na rede | A lista da organização e a do time, em **Rede** |
| O endereço não existe, ou leva a uma rede interna | O nome; se o servidor é interno, veja [abaixo](#servidores-internos) |
| Não respondeu a tempo | Se ele está no ar, e a regra do tempo |
| O certificado não é aceito | Se ele venceu, ou se a CA é interna |
| Recusou a credencial | O nome do cabeçalho, o `Bearer` antes do token e a validade |
| Recusou o pedido | O caminho, que costuma acabar em `/mcp`. Redirecionamentos não são seguidos |
| Não como um servidor MCP | O caminho, e se ele atende por *Streamable HTTP* |
| Passa do tamanho | A regra do tamanho da resposta |
| Não diz onde se faz o login | Se o servidor usa OAuth e segue a especificação atual; se aceita um token fixo, troque a credencial para cabeçalhos |
| Diz ser outro endereço | O endereço cadastrado: use o que a documentação do servidor traz |
| O endereço de login não respondeu | Se ele está no ar e, se for interno, [a faixa liberada](#servidores-internos) |
| Dados incompletos, ou sem PKCE | Com quem mantém o servidor de login: a plataforma não abre exceção |
| A página de login fica em outro endereço | Com quem mantém o servidor de login: ele precisa dizer na volta quem respondeu (`iss`, RFC 9207) |
| Passou a indicar outro endereço de login | Se a mudança é legítima, na documentação do servidor. Só então aprove |

## Regras (administrador)

Em **Organização**, "Regras da organização":

| Regra | No arquivo | Padrão | Faixa |
|---|---|---|---|
| Servidores MCP pessoais | `profiles.personalMcp` | ligados; o perfil Restrito desliga | |
| Servidores MCP com o login de cada pessoa | `profiles.mcpLogins` | desligados | |
| Servidores MCP por perfil | `profiles.maxMcpServers` | 10 | 1 a 50 |
| Resposta de um servidor MCP | `profiles.maxMcpKb` | 1024 KB | 16 a 8192 KB |
| Espera por um servidor MCP | `profiles.mcpSeconds` | 60 s | 5 a 600 s |

Em cada time, o administrador pode desligar os pessoais e os com o login de cada pessoa; ligar o que a organização desligou, não. Quem já tinha desligado as skills pessoais fica também com os servidores pessoais desligados depois da atualização.

Cada sandbox faz até 8 pedidos ao mesmo tempo, somando todos os servidores.

## Servidores internos

Um nome que leva a uma rede interna é recusado, mesmo liberado em **Rede**. Quem cuida da instalação libera a faixa:

| Variável | Helm | O que faz |
|---|---|---|
| `CP_MCP_ALLOWED_CIDRS` | `mcpServers.allowedCIDRs` | Faixas liberadas, separadas por vírgula (ex.: `10.20.30.0/24`). Libere só a rede dos servidores: qualquer pessoa que possa cadastrar um passa a alcançá-la |
| `CP_MCP_PROXY` | `mcpServers.proxy` | Proxy HTTP por onde os pedidos saem. Com ele, quem confere o IP do destino é o proxy |

São independentes das dos [webhooks](../development/webhooks.md#destinos-internos).

## Auditoria

O cadastro, a mudança e o apagar ficam na [auditoria](auditoria.md) (`mcp.create`, `mcp.update`, `mcp.delete`), assim como as ferramentas que mudaram (`mcp.changed`) e cada uso (`mcp.use`), com o servidor, a ferramenta e a sessão. Se outra pessoa já [conduziu a sandbox](../adr/0034-conduzir-a-sessao.md), o registro traz o nome dela: não dá para saber de quem foi cada pedido. Das recusas de ferramentas fora da lista ficam até 20 por hora em cada sandbox. Os argumentos e as respostas nunca são guardados. Dos servidores pessoais, a administração vê que houve a mudança ou o uso (`mcp.personal_*`), sem o detalhe. No arquivo exportado e nos webhooks, o nome da sessão não sai.

Do login de cada pessoa ficam a aprovação do endereço (`mcp.issuer`), conectar, desfazer, a renovação que falhou e a escolha das tarefas (`mcp.login_connect`, `mcp.login_disconnect`, `mcp.login_failed`, `mcp.login_tasks`), nunca um código ou token.

## Se o agente não vir o servidor

- A sessão começou antes dele: aplique o perfil novo e abra outra.
- O painel da sessão diz que **a sandbox é de antes** dos servidores MCP: crie outra.
- A linha dele diz **desligado** ou **não chega aos agentes**: abra-a para ver o motivo.
- "este servidor MCP não está liberado para tarefas que rodam sem ninguém por perto": é a opção [acima](#tarefas-sem-ninguém-por-perto).
- Depois de [restaurar um backup](backup.md), todos voltam desligados e sem credencial. Abra cada um, informe os cabeçalhos e ligue. As conexões das pessoas não voltam: cada uma conecta de novo.
