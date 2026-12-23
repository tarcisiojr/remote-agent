# 0042 — Mudanças e anexos numa sessão compartilhada, com permissão própria

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O [ADR 0021](0021-compartilhar-sessao.md) deixou anexos, mudanças e preview só com o dono. Quem acompanha uma sessão para revisar junto precisa do diff e, às vezes, do arquivo que o agente recebeu. Sem isso, o dono os manda por fora, sem prazo nem registro.

Cada um mostra uma coisa diferente. O repositório é da sandbox, e não da sessão. Um anexo pode ser um `.env`. O preview roda código da sandbox no navegador de outra pessoa.

## Decisão

- **Uma permissão para cada, e nenhuma vem com o convite.** O dono liga e desliga por pessoa, ou de uma vez para quem veio pelo convite a um time. Os convites que já existiam não ganham nada, e convidar de novo não muda o que está ligado.
- **O preview fica para depois.** Ele pede uma origem por convite e um corte dentro de conexões que a aplicação da sandbox controla. Mudanças e anexos funcionam sem ele. Veio depois, no [ADR 0050](0050-preview-no-convite.md).
- **Só leitura, por rotas próprias** (`/shared-sessions/{id}/changes` e `/attachments`), que recebem o id do convite. Nenhuma rota do dono passou a aceitar outra pessoa.
- **A organização decide o que se pode oferecer, e o time só restringe.** Mudanças vêm ligadas (`sharing.changes`): quem vê a tela já vê boa parte delas. Anexos vêm desligados (`sharing.attachments`).
- **Desligar a regra apaga a permissão.** Ligar de novo não a devolve: o dono decidiu com outra regra em vigor. O mesmo vale se a sandbox muda de time, e por isso a permissão guarda o time em que foi dada.
- **Cada leitura é uma conexão registrada, como a da tela.** É conferida antes de começar e outra vez com a resposta pronta. O que encerra o acesso cancela as que estão abertas, e um download no meio é abortado, para o navegador não tomar um pedaço pelo arquivo.
- **Cada pedido muda só a permissão que cita,** e o que desliga vale antes de qualquer recusa. Uma tela desatualizada não religa o que o dono acabou de desligar.
- **Pedidos iguais e simultâneos usam uma consulta só,** e a sandbox atende no máximo duas de quem acompanha por vez. A permissão é conferida por pessoa, antes e depois da resposta.
- **As mudanças são da sandbox inteira, com o que não foi commitado, e a tela diz isso ao ligar.** O diário dos agentes não vai: traz as instruções e os comandos de todas as sessões.
- **Os anexos são só os da conversa.** O `agentd` passa a guardar cada um numa pasta com o nome e o nascimento da sessão. Os enviados antes não aparecem, porque não se sabe de qual sessão são.
- **O conteúdo de um anexo é tratado como hostil:** sempre `application/octet-stream`, para baixar, sem prévia na origem da plataforma. A lista vem de dentro da sandbox e é conferida, e nada afirma que foi o dono quem enviou.
- **Administrar não abre nada.** Vale a regra dos convites: só pelo nome.
- **Token de API não liga nem lê.**

## Alternativas consideradas

- **Um nível a mais no convite, como "ver tudo":** juntaria riscos diferentes num clique, e um recurso novo entraria sozinho em convites antigos.
- **Mostrar só as mudanças da sessão:** o git não sabe qual sessão mudou um arquivo. Deduzir pelo diário dos agentes prometeria um limite que um comando no terminal fura.
- **Mostrar também os anexos antigos, sem a sessão:** abriria o que foi enviado em outra conversa.
- **Guardar os anexos no control plane:** daria para mostrá-los com a sandbox desligada, mas a plataforma passaria a guardar o conteúdo das pessoas.
- **Prévia de imagens:** útil, mas é conteúdo de outra pessoa na origem da plataforma. Fica para quando houver uma origem separada.
- **Só suspender a permissão enquanto a regra está desligada:** meses depois, ligar a regra reabriria acessos de que ninguém se lembra.

## Consequências

- **O que foi lido ou baixado não volta.** A tela diz isso ao ligar os anexos.
- O corte é no servidor e na hora. O que já está na tela da pessoa some em até 5 segundos, quando a página confere o convite.
- Sem contato com a sandbox ou com o banco, nada se abre: a leitura é recusada, e a pessoa tenta de novo.
- A auditoria guarda quem ligou, desligou e baixou. O nome do arquivo só aparece para o dono da sandbox.
- Sandboxes criadas antes deste recurso mostram as mudanças, e não os anexos.
- Se o agente cria, apaga ou troca um arquivo da pasta de anexos, a lista reflete isso: a pasta é da sandbox.
- Um download em que a sandbox para de enviar acaba em 30 segundos.
- A restauração de um backup apaga os convites, e com eles as permissões.
