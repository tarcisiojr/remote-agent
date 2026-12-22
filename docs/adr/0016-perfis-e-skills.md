# 0016 — Perfis e skills em três níveis, entregues pela plataforma

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

As instruções da instalação e do blueprint são iguais para todo mundo e só mudam com uma implantação. Cada pessoa repetia em todo pedido o que o time já combinou, ou copiava skills à mão para cada sandbox. O repositório resolve o que é dele, mas não o que vale para vários repositórios ou para uma pessoa.

Texto que entra em todo agente é também um caminho de ataque: roda com a conta de quem recebe, não de quem escreveu.

## Decisão

- **Um perfil é um texto em Markdown mais skills** no formato aberto [Agent Skills](https://agentskills.io), em três níveis: organização, time e pessoa. O repositório continua com o que é dele.
- **A ordem é organização, time da sandbox, pessoa e blueprint.** Entre skills de mesmo nome vale a do nível de cima, e a tela mostra a que ficou escondida. O texto diz ao agente de onde veio cada parte. **Isso orienta o modelo, não o obriga:** quem limita o que ele faz continua sendo a sandbox, a rede e as permissões da conta.
- **O perfil pessoal é só da pessoa.** Nem o administrador lê o conteúdo; na auditoria ele vê que houve mudança.
- **Só pessoas escrevem.** Não há ferramenta do agente para isso: ele lê conteúdo de terceiros, e uma skill plantada sobreviveria à sandbox.
- **Scripts e comandos que rodam sozinhos nascem proibidos.** A organização pode liberar, e o time pode manter a proibição. São opções, como os limites de tamanho.
- **O `agentd` busca o pacote no Relay**, com o token da sandbox. O control plane decide de quem ela é: a sandbox não escolhe. O pacote tem um hash, conferido antes de gravar.
- **As skills ficam em pastas só da plataforma**, criadas na imagem por `root`. Cada adaptador diz onde o agente dele procura (`SkillsDir`); quem não conhece skills recebe um índice nas instruções. As pastas da pessoa e do repositório não são tocadas.
- **A sandbox sobe sem o perfil se ele falhar** ou demorar mais de 10 segundos. Vale o último aplicado, o motivo aparece na atividade e o `agentd` segue tentando.
- **Mudar o perfil não muda uma sandbox em uso.** Ela mostra que há um novo, e a pessoa aplica quando quiser. Retomar uma sandbox suspensa também aplica.
- **As versões ficam no banco**, as últimas 20, com autor, data e hash.

## Alternativas consideradas

- **Volume compartilhado com as skills:** mais simples de montar, mas um time leria o do outro, e mudar o volume mudaria sandboxes em uso.
- **Variável de ambiente na criação:** o conteúdo apareceria na descrição do container, com limite de tamanho, e só mudaria recriando a sandbox.
- **Gravar no `~/.claude` da pessoa:** é compartilhado entre as sandboxes dela e tem o que ela mesma pôs lá.
- **Importar de um repositório git:** traz atualização automática de texto que ninguém reviu. Fica para outra demanda, com aprovação.
- **O administrador ler os perfis pessoais:** daria visibilidade, mas ali cabe o que a pessoa não escreveria para outros. Ele pode desligar as skills pessoais.

## Consequências

- Um agente novo na plataforma declara `SkillsDir` no adaptador.
- Uma sandbox criada com uma imagem anterior a esta versão recebe as instruções, mas não as skills: não tem as pastas. O aviso pede para criar outra.
- O agente roda com o mesmo usuário do `agentd`: dentro da sandbox dele, pode alterar os arquivos entregues e o que o `agentd` informa ter aplicado. Isso só afeta aquela sandbox, e a próxima partida regrava tudo, inclusive o que ele tiver deixado somente leitura.
- Uma sessão aberta segue com as instruções que leu, mas pode ler o arquivo novo de uma skill se a abrir depois de a pessoa aplicar.
- Quem edita o perfil do time ou da organização influencia agentes que agem com a conta de outros. Por isso quem recebe vê autor, data e conteúdo, e pode dispensar a skill que não for obrigatória. As instruções não se dispensam.
