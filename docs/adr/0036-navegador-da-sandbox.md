# 0036 — Navegador sem tela na sandbox, conduzido pelo agente

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O agente muda uma tela e não vê o resultado. Quem usa instala um navegador em cada blueprint, com um servidor MCP que depende do client, ou confere tudo à mão. O navegador precisa servir a qualquer agente, não pesar para quem não usa, não abrir um caminho novo para fora e mostrar o que o agente viu ao dono da sandbox.

## Decisão

- **É o Chromium sem tela do Debian**, com as bibliotecas e as fontes dele, numa imagem própria. Ela é montada só para leitura em `/opt/browser`, como as dos agentes, e só nas sandboxes de blueprints que o ligam. A imagem base não muda. Como as dos agentes que vêm com a plataforma, a do navegador não é assinada nem impedida pelas regras: quem opera a escolheu na configuração. Ela é verificada contra falhas conhecidas, e o resultado aparece em **Configurações → Segurança**.
- **Quem o conduz é o `agentd`**, por ferramentas `browser_*` do MCP da plataforma. O client do agente não precisa saber de nada. Cada sessão tem a página dela, com os próprios cookies.
- **O canal de controle é um pipe entre os dois processos**, e não uma porta. O plano pedia uma porta só em loopback; sem porta, nem outro processo da sandbox se conecta.
- **Tudo o que não é a própria sandbox sai pelo proxy**, com a lista do blueprint e a recusa da rede interna ([ADR 0032](0032-endereco-dos-destinos-liberados.md)). O navegador não resolve nomes, e as exceções de fábrica do Chromium, que incluem os metadados das nuvens, são desligadas. Também são desligados o QUIC e o WebRTC fora do proxy.
- **Uma página de fora não alcança o `localhost`.** A que o agente abre num endereço de fora fica num contexto à parte, em que até o `localhost` vai ao proxy, que o recusa. Isso vale para tudo o que a página pede: `fetch`, imagens, `iframe` e WebSocket. O bloqueio do próprio Chromium (Local Network Access) não serviria, porque atrás de um proxy ele não sabe de onde a página veio.
- **O isolamento interno do Chromium fica desligado** (`--no-sandbox`). Ele precisa criar namespaces, o que a sandbox recusa, e aceitar isso pediria uma capability ou um seccomp mais aberto. Quem isola é a sandbox: o navegador roda com o usuário dela, sem root nem capability. Uma página que explorasse uma falha do Chromium teria o que o agente já tem, que executa comandos ali: os arquivos e os segredos daquela sandbox, e a rede do blueprint. Não teria mais que isso.
- **O ambiente do navegador é vazio:** as variáveis e os segredos da pessoa não são passados a ele, e o perfil é temporário.
- **O que vem da página é marcado como conteúdo de terceiros**, entre marcas aleatórias que a página não adivinha.
- **O print é do dono**, com a regra dos anexos: nem quem administra o vê, e nenhum token de API o lê. Fica no banco, com até 512 KB, 30 por sandbox e prazo de 7 dias, ajustável de 1 hora a 30 dias. O endereço é guardado sem a consulta.
- **A organização e o time desligam o navegador** (`sandbox.browser`), e isso vale também nas sandboxes abertas.
- **A memória é conferida antes.** Com menos de 512 MB livres, o navegador não abre e diz o motivo ao agente. Abaixo de 128 MB, ele é fechado. Se ainda assim faltar, é o primeiro processo que o Linux encerra.

## Alternativas consideradas

- **Instalar na imagem base:** uns 480 MB a mais para todos.
- **Um servidor MCP de navegador dentro da sandbox:** depende do client, não guarda o print para o dono e traz um ambiente Node a mais.
- **Um navegador num container à parte:** isolaria melhor a página, mas não alcançaria o `localhost` da sandbox sem abrir a rede entre os dois.
- **Permitir namespaces de usuário na sandbox:** ligaria o isolamento do Chromium, mas daria ao agente uma superfície do kernel que hoje ele não tem.
- **Guardar os prints no workspace:** entrariam por engano num commit e não teriam prazo.
- **Interceptar os pedidos ao `localhost`** (`Fetch.enable`): não vê WebSocket, e cada `iframe` precisaria do próprio controle.

## Consequências

- **O bloqueio do `localhost` depende de onde a página começou.** Se a aplicação da sandbox levar a um site de fora, por link ou redirecionamento, ele continua no contexto dela e pode chamar outros serviços da sandbox. Lê só o que eles permitem a outros sites (CORS) e o que aceitam por WebSocket. É assim porque um login externo precisa voltar à aplicação. Um serviço que muda algo sem conferir quem pede continua exposto nesse caso.
- A mesma sessão tem até duas páginas, a da aplicação e a de fora, com cookies separados.
- Quem opera constrói e atualiza a imagem do navegador, como as dos agentes. Vem desligada.
- **O que resta:** uma página maliciosa aberta pelo agente pode tentar uma falha do Chromium e agir como ele. As defesas são as da sandbox, a lista de rede e a atualização da imagem.
- No Kubernetes, o cgroup v2 pode encerrar o container inteiro quando falta memória. Por isso o limite é conferido antes, e não só na hora.
- Um certificado de CA próprio da empresa não é reconhecido: só abre o que tem um certificado público, ou a aplicação em `localhost`.
- Anexar um print ao MR ou PR ainda é manual: o dono baixa e anexa. O GitLab tem uma API de envio; o GitHub não.
