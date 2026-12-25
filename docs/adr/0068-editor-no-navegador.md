# 0068 — Editor de código no navegador

- **Status:** Aceito
- **Data:** 2026-12-24
- **Emendado em:** 2026-12-25, com o envio e a atualização pelo editor

## Contexto

O [ADR 0065](0065-editor-na-maquina-da-pessoa.md) abre a sandbox no editor que a pessoa já usa, por SSH. Quem não pode instalar um programa na própria máquina continua sem como mexer no código. O que falta é pequeno: navegar pelos arquivos, ler, editar com a ajuda da linguagem e commitar. Terminal e execução do projeto já existem na sessão, com o agente.

Um editor completo na web é um servidor que roda o código das extensões e dos servidores de linguagem sobre o conteúdo do workspace, que é hostil.

## Decisão

- **Um ambiente à parte, ao lado do da sandbox**, e não um processo dentro dela. Há no máximo um por sandbox. Ele nasce quando o dono abre e acaba depois de 15 minutos sem ninguém, no prazo, ou com a sandbox. No Kubernetes é um pod no mesmo nó, porque o volume do workspace é `ReadWriteOnce`.
- **O que ele tem:** a imagem da sandbox, o workspace, o editor montado só para leitura e uma pasta temporária. **O que ele não tem:** a pasta de login dos agentes, a configuração deles, segredos, variáveis da pessoa ou do time e credencial de git. O isolamento é o da sandbox: sem root nem capability, sem token do cluster, a mesma rede e o mesmo proxy, com a lista da sandbox.
- **Nenhuma porta aberta.** O `agentd`, num modo só para isto, liga para o Relay com um token de um tipo próprio. O Relay o aceita para uma coisa: alcançar a porta do editor. Terminal, sessões, ferramentas e perfil recusam esse token. (O git o aceita desde a [emenda](#emenda-de-2026-12-25-enviar-e-atualizar-pelo-editor).)
- **Um endereço por editor**, no domínio de preview e no desenho do [ADR 0050](0050-preview-no-convite.md): link de um minuto, cookie só daquele endereço, e login, regra e sandbox conferidos a cada pedido. Encerrar corta as conexões na hora. Sem domínio de preview, a plataforma não o oferece e diz por quê.
- **Só o dono abre.** Quem administra, quem tem convite e quem tem token de API são recusados.
- **Desligado de fábrica** (`sandbox.webEditor`), à parte da regra do editor na máquina, com prazo (`sandbox.webEditorSeconds`, 8 horas) e memória (`sandbox.webEditorMemoryMb`, 2 GB). O time só desliga, encurta e reduz. Quem desliga vê antes quantos estão abertos, e eles acabam na hora.
- **Tudo na memória do control plane**, como no ADR 0065: um reinício encerra os editores, e uma faxina apaga o ambiente que ninguém conhece.
- **O que ele reserva conta no uso** da sandbox: painel, custo e orçamento do time. Orçamento esgotado não abre. Ele não gasta uma vaga de sandbox ligada.
- **O `code-server`, com extensões fixas na imagem:** Go, Java, Python e o TypeScript que já vem, em versões fixas e com a soma conferida, do Open VSX. A loja fica desligada.
- **Sem terminal, tarefas e depurador.** Os binários do terminal e as extensões de depuração saem da imagem, e os menus, da tela. **Isso evita confusão; não é barreira.** O servidor de linguagem e os hooks do git executam o que está no workspace. Quem contém isso é o ambiente, que não alcança mais do que a sandbox já alcança.
- **O commit é da pessoa**, sem a marca do agente. O envio sai pela plataforma, com as regras de branch e a auditoria (na primeira versão, só pedindo ao agente; veja a emenda).

## Alternativas consideradas

- **Rodar o editor dentro da sandbox:** ele veria o login do agente e os segredos, e disputaria memória com o trabalho dele.
- **Um editor feito por nós, só com a parte da tela:** não teria os servidores de linguagem, que são o que falta a quem não tem o próprio editor.
- **O pod exposto por um Service ou Ingress:** abre uma porta para um servidor hostil dentro do cluster e um segundo lugar para conferir quem entra.
- **Extensões escolhidas pela pessoa:** cada uma é código de terceiros com acesso ao workspace, e a licença da loja da Microsoft não permite usá-la aqui.
- **A extensão de Python da Microsoft:** traz o depurador junto. O basedpyright cobre o que o editor oferece, menos a hierarquia de tipos.
- **Guardar os editores no banco:** eles sobreviveriam a um reinício, e uma restauração traria de volta acessos já cortados.

## Consequências

- Mais uma imagem grande para publicar, varrer e manter em dia: perto de 900 MB no Docker.
- Atualizar o control plane encerra os editores. O salvamento é automático, um segundo depois de digitar: perde-se no máximo isso.
- A pessoa e o agente podem mexer no mesmo arquivo. O editor relê o que mudou; com uma edição ainda não salva, recusa gravar por cima e mostra a comparação.
- Onde a sandbox roda numa VM própria (Kata), o aviso de arquivo mudado pode não atravessar de uma para a outra. Isso não foi testado.
- Sem espaço no nó da sandbox, o editor não abre, mesmo com outros nós livres.
- Um cluster precisa de `ImageVolume`, como para os agentes.

## Emenda de 2026-12-25: enviar e atualizar pelo editor

Quem edita espera publicar pelos botões do próprio editor, como em outras ferramentas. Pedir ao agente é um desvio, e gasta uma conversa para um comando.

- **O git do editor passa pelo Relay, como o da sandbox.** O token da conta continua só no control plane, que o acrescenta ao pedido.
- **O acesso é o token que o editor já tinha**, aceito agora também na rota do git, e em mais nenhuma. O Relay diz de qual editor é o pedido, tirando-o do token. O control plane confere a cada pedido se o editor está aberto, se a regra continua ligada e se a pessoa ainda tem acesso, e descobre dali a sandbox. O fim do editor recusa os pedidos novos e interrompe os que estão em andamento.
- **Mais estreito que a sandbox:** ela lê sem credencial outros repositórios do mesmo servidor; o editor, só o dela. Por isso ele não busca submódulos, nem quando a configuração do repositório manda.
- **As regras são as da sandbox**, sem uma segunda lista: branch protegido, opções de push, conta do time, sandbox só de leitura e parte de tarefa dividida. Não há regra nova para ligar o envio: quem liga o editor o liga.
- **O registro é da pessoa que abriu o editor**, sem sessão nem agente, mesmo que o pedido diga outra coisa.
- **O editor não herda o token, e ele não vai para arquivo.** O git o pede ao `agentd` por um socket local. Ele continua no ambiente com que o `agentd` começou, em `/proc`, que um processo do mesmo usuário pode ler; isso não dá mais acesso do que o socket já dá. A configuração vai para o HOME do editor: a do repositório é a mesma da sandbox.
- **Atualizar um branch com commits dos dois lados faz um merge**, a não ser que o repositório diga outra coisa: os commits da pessoa não são reescritos, e o conflito fica à vista no editor.
- **O push do editor passa por um atalho do `agentd`** que põe o motivo da recusa na primeira linha. Sem ele, a extensão de git responde a toda recusa com "tente um Pull antes".

**O que isso abre:** o código do projeto roda no editor e alcança esse socket. Ele pode ler e publicar no repositório da sandbox, dentro das regras de branch, o que já podia fazer de dentro dela. A diferença está no registro: um hook deixado pelo agente no repositório publica com a marca do editor, e não com a dele. A auditoria garante de que ambiente o push saiu, e não quem apertou o botão. Quem precisa separar os dois exige revisão no servidor de código.

Alternativas descartadas: entregar o token da conta ao editor (o código do projeto o levaria embora); usar o acesso da sandbox (abriria as ferramentas da plataforma e não acabaria com o editor); e um botão na página da sessão (não atualiza, e a pessoa procura o envio onde fez o commit).
