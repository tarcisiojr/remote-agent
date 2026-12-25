# 0065 — Editor na máquina da pessoa

- **Status:** Aceito
- **Data:** 2026-12-24

## Contexto

Quem quer mexer no código da sandbox com o próprio editor hoje precisa clonar o repositório na máquina e levar as mudanças pelo git. Os editores já sabem trabalhar numa máquina remota, e o caminho comum a eles é o SSH.

Isso abre um shell na sandbox a quem está fora do navegador, e liga um ambiente hostil a um programa na máquina da pessoa.

## Decisão

- **Conexão pelo editor local, por SSH**, antes de um editor no navegador. Serve a qualquer editor que fale SSH, sem escolher um produto nem pôr outro servidor web na sandbox.
- **O servidor SSH é o `agentd`, sem porta aberta.** O editor chama o `ra-editor`, que abre um WebSocket com o control plane; ele segue pelo Relay e pela conexão que o `agentd` já mantém. Nada na sandbox escuta, e a rede não muda no Docker nem no Kubernetes.
- **Quem autentica é a plataforma, e não o SSH.** A pessoa cria na página um código que serve uma vez, em até 5 minutos. O `ra-editor` o troca por uma credencial de uma pessoa, um login e uma sandbox. Não há chave para guardar na sandbox. A chave de host só existe na memória do `agentd`, muda quando ele reinicia e não é conferida: ela não provaria nada numa sandbox hostil, e quem diz com qual delas se fala é a plataforma, pelo TLS.
- **Tudo na memória do control plane**, só com o hash. Um reinício, ou a troca da réplica ativa, encerra os acessos. Em troca, nenhum backup os traz de volta.
- **Desligado de fábrica** (`sandbox.editor`), com prazo (`sandbox.editorSeconds`, 8 horas). O time só desliga e encurta.
- **O acesso acaba com o que o permitiu:** o login, a conta, o segundo fator exigido, o time, a regra, a sandbox suspensa ou que mudou de time. As mudanças avisam na hora, pelo caminho do terminal; uma conferência a cada 30 segundos cobre o resto. Sem resposta do banco por um minuto, ele também cai.
- **Só o dono.** Quem administra, quem tem convite e quem tem token de API não abrem.
- **Da sandbox para a máquina, só o que a pessoa pedir na linha de comando.** Quem garante é a máquina dela, porque o servidor SSH está do lado hostil. A configuração gerada vem primeiro e desliga o que vale pelo primeiro valor. O que o `ssh` soma de todos os blocos (encaminhamentos, `SendEnv`, `SetEnv`) não tem como ser desligado dali: o `ra-editor` lê a configuração final com `ssh -G`, no `connect` e a cada conexão, e recusa. `ClearAllForwardings` não serve, porque limpa também o `-D` de que os editores dependem. Do editor para a sandbox, só o `localhost` dela, menos a porta interna do `agentd`.
- **Um editor conectado conta como uso**, e a sandbox não é suspensa. O Relay guarda quando a última conexão fechou, e a ociosidade conta dali: uma queda da rede não suspende quem está trabalhando. Como o acesso tem prazo, um editor esquecido não a segura para sempre.
- **O que se faz pelo editor é da pessoa:** o shell não recebe as variáveis com que o `agentd` marca o trabalho do agente.
- **O `ra-editor` sai na imagem web**, que já é construída, verificada e assinada em cada versão. A página mostra o comando que o baixa e confere a soma SHA-256 antes de deixá-lo rodar.

## Alternativas consideradas

- **Editor no navegador (`code-server`):** mais uma imagem grande para manter e corrigir, um servidor web dentro da sandbox servido por um domínio próprio, e só um editor. Veio depois, num ambiente à parte ([ADR 0068](0068-editor-no-navegador.md)).
- **`sshd` na sandbox:** pede porta, chave e root, e tudo isso ficaria ao alcance do agente.
- **Chave SSH da pessoa cadastrada na plataforma:** vale para sempre e para todas as sandboxes, e não acaba com o login.
- **Túnel do próprio fabricante do editor:** passa o código por um serviço de fora e só serve a um editor.
- **Guardar os acessos no banco:** sobreviveriam ao reinício, e também a uma restauração, que devolveria acessos já cortados.
- **Um certificado SSH curto:** exige uma autoridade para guardar e trocar, e a conexão já passa por quem decide.

## Consequências

- A pessoa instala um programa e o atualiza com a plataforma.
- Atualizar o control plane derruba os editores, e cada pessoa cria outro código.
- O editor instala na sandbox a parte dele e as extensões. Onde a rede é fechada, elas vão pela máquina da pessoa ou esperam a liberação dos destinos.
- Os arquivos podem ser copiados para a máquina da pessoa. É por isso que a regra vem desligada.
- O `ssh -G` roda os `Match exec` da pessoa mais uma vez por conexão. Ele não vê a linha de comando, um arquivo dado com `-F` nem um `Match` por tipo de comando.
- O editor não conta como uso do login: com um limite de tempo sem uso, quem trabalha só nele cai.
- O editor confia no que roda na sandbox, como em qualquer SSH: uma falha nele pode ser explorada por ela. Do nosso lado, só tiramos o que não precisa existir.
