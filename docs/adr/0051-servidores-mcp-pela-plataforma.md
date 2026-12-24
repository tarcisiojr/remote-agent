# 0051 — Servidores MCP do cadastro, atendidos pela plataforma

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

Cada pessoa configurava à mão os servidores MCP do agente, dentro da sandbox, com o segredo num arquivo que o agente lê. Não havia como a organização ou um time oferecer um servidor a todos, nem saber quem usou o quê.

Um servidor MCP junta três riscos: uma credencial, um destino de rede e um texto escrito por terceiros que chega a um agente capaz de agir.

## Decisão

- **A plataforma atende o agente no lugar do servidor.** A configuração do agente aponta para o endereço local do `agentd`, como as ferramentas da plataforma. O pedido passa pelo Relay, e o control plane fala com o servidor e acrescenta os cabeçalhos. O valor deles fica só no cofre.
- **O que volta passa sem a credencial.** Um servidor pode repetir o que recebeu. A plataforma troca por `***` o valor de cada cabeçalho nas respostas, nas descrições e nos erros, também sem o esquema (`Bearer`) e escapado. Um valor de menos de 8 caracteres não é trocado: aparece em textos comuns, e a troca os estragaria.
- **Tudo é conferido a cada pedido:** se a sandbox recebe o servidor, se ele está ligado, se a tarefa pode usá-lo, se o destino está nas listas de rede da organização, do time e do blueprint, e se a ferramenta está entre as permitidas. Desligar vale na hora.
- **O destino passa pela trava dos webhooks** ([ADR 0015](0015-webhooks-de-saida.md)): HTTPS, IP conferido na conexão, sem redirecionamento. A rede interna só com `CP_MCP_ALLOWED_CIDRS`, à parte da dos webhooks.
- **Três níveis**, como os [perfis](0016-perfis-e-skills.md): organização, time e pessoa. Quem cuida dos de um time são os maintainers e a administração, porque eles levam credenciais.
- **Só ferramentas.** Recursos, prompts e o que o servidor pediria à pessoa ficam de fora. Cada pedido abre e fecha uma sessão no servidor.
- **Tarefas sem ninguém por perto** só usam o servidor em que alguém ligou isso.
- **A tradução para cada agente fica no adaptador** (`MCPConfig`). Um agente que não a tem aparece na tela como quem não os recebe.
- **Uma ferramenta que muda** desde a última conferência é avisada uma vez, até alguém testar, a quem salvou o servidor ou, se a pessoa não cuida mais dele, a quem cuida hoje. Ela continua valendo.
- **De um mesmo nome vale o do nível de cima**, mesmo quando ele não chega à sandbox: numa tarefa, um servidor pessoal não toma o lugar do da organização que ninguém liberou.
- **Uma mudança parte da versão lida.** Se outra pessoa mudou o servidor no meio, a segunda é recusada, para não desfazer uma restrição sem ver.
- **A auditoria** guarda servidor, ferramenta e sessão, nunca os argumentos.

## Alternativas consideradas

- **Entregar a configuração com o segredo à sandbox:** é o que se fazia à mão. O agente leria a credencial, e trocá-la exigiria alcançar cada sandbox.
- **Pôr o cabeçalho no proxy de saída:** ele não abre o TLS, e abri-lo daria a ele o conteúdo de todo o tráfego.
- **Bloquear a ferramenta que mudou:** pararia o trabalho a cada atualização do servidor. A lista de ferramentas permitidas já segura as novas para quem precisa.
- **Servidores por comando:** rodam dentro da sandbox, e o segredo teria de ir junto.
- **OAuth por pessoa:** pede um cadastro de aplicação e a renovação de tokens por servidor. Fica para depois. Depois decidido no [ADR 0061](0061-login-de-cada-pessoa-nos-servidores-mcp.md).

## Consequências

- O control plane passa a levar esse tráfego. O tamanho e o tempo de cada pedido têm limite, e cada sandbox faz até 8 ao mesmo tempo.
- Não servem os servidores que dependem de uma sessão contínua ou que fazem perguntas à pessoa no meio do uso (`elicitation`, `sampling`).
- A credencial é uma só para todos que recebem o servidor: do lado dele, todos são a mesma conta. Quem fez o quê está na auditoria da plataforma.
- Um servidor que codifique a credencial antes de repeti-la (em base64, por exemplo) ainda a leva à sandbox. A troca segura o descuido, não a má-fé: quem já recebe a credencial pode mandá-la a qualquer lugar.
- O texto que o servidor devolve continua sendo de terceiros. O agente lê esse aviso, mas é uma orientação, não uma trava.
- A restauração de um backup desliga os servidores e os deixa sem credencial.
