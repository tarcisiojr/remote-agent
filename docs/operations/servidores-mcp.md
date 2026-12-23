# Servidores MCP

Um servidor MCP dá ferramentas de fora ao agente: buscar na documentação, consultar erros, ler um painel. Cadastre-o uma vez em **Configurações → Perfis e skills → Servidores MCP**, e ele chega às sandboxes, em qualquer agente que os aceite. O porquê do desenho está no [ADR 0051](../adr/0051-servidores-mcp-pela-plataforma.md).

**A plataforma não entrega a credencial à sandbox.** O pedido do agente sai por ela, que acrescenta os cabeçalhos. Se o servidor repetir um valor na resposta, ele chega ao agente como `***`. Isso não vale para valores de menos de 8 caracteres nem para um servidor que os codifique: use tokens longos e servidores em que você confia.

## O que serve hoje

| | |
|---|---|
| **Serve** | Servidor remoto por HTTPS (*Streamable HTTP*), com uma credencial fixa num cabeçalho, ou sem nenhuma |
| **Ainda não** | Os que pedem o login de cada pessoa (OAuth), os que rodam por comando (*stdio*), os que só falam o SSE antigo e os que dependem de uma sessão contínua ou fazem perguntas no meio do uso |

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

> **Do lado do servidor, todos são a mesma conta:** a da credencial cadastrada. Use uma com o mínimo de acesso, de preferência só de leitura.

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

## Regras (administrador)

Em **Organização**, "Regras da organização":

| Regra | No arquivo | Padrão | Faixa |
|---|---|---|---|
| Servidores MCP pessoais | `profiles.personalMcp` | ligados; o perfil Restrito desliga | |
| Servidores MCP por perfil | `profiles.maxMcpServers` | 10 | 1 a 50 |
| Resposta de um servidor MCP | `profiles.maxMcpKb` | 1024 KB | 16 a 8192 KB |
| Espera por um servidor MCP | `profiles.mcpSeconds` | 60 s | 5 a 600 s |

Em cada time, o administrador pode desligar os pessoais; ligar o que a organização desligou, não. Quem já tinha desligado as skills pessoais fica também com os servidores pessoais desligados depois da atualização.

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

## Se o agente não vir o servidor

- A sessão começou antes dele: aplique o perfil novo e abra outra.
- O painel da sessão diz que **a sandbox é de antes** dos servidores MCP: crie outra.
- A linha dele diz **desligado** ou **não chega aos agentes**: abra-a para ver o motivo.
- "este servidor MCP não está liberado para tarefas que rodam sem ninguém por perto": é a opção [acima](#tarefas-sem-ninguém-por-perto).
- Depois de [restaurar um backup](backup.md), todos voltam desligados e sem credencial. Abra cada um, informe os cabeçalhos e ligue.
