# 0034 — Conduzir a sessão de outra pessoa, com o dono presente

- **Status:** Aceito; o [ADR 0055](0055-dono-ausente-e-relay-antigo.md) muda como se sabe que o dono está presente
- **Data:** 2026-12-23

## Contexto

O [ADR 0021](0021-compartilhar-sessao.md) deixou por último o nível em que a pessoa convidada digita. Quem digita num terminal tem um shell: lê os arquivos e as variáveis que ele alcança, usa o login do agente e publica com a conta do dono. Não há como dar o teclado e segurar a conta.

Ainda assim, trabalhar junto às vezes pede isso, e sem o recurso as pessoas o fazem por fora, com a tela compartilhada de outro programa, sem prazo nem registro.

## Decisão

- **Vem desligado.** A organização liga (`sharing.drive`), e o time só desliga ou encurta o prazo máximo (`sharing.driveSeconds`, 30 minutos de fábrica, de 5 minutos a 1 hora). Depois, o dono decide a cada vez.
- **O controle é um empréstimo curto sobre um convite, e não um nível dele.** O dono só o dá a quem já está vendo a sessão e divide um time com ele. Quando acaba, a pessoa volta a só ver. Um nível gravado no convite valeria sem o dono perceber.
- **Uma pessoa por vez em cada sandbox.** A marca nos commits é da sandbox, e duas pessoas digitando não saberiam o que a outra fez.
- **O dono precisa estar com a sessão aberta.** Se ele a fecha, ou se a conexão dele cai, o controle acaba. É o que faz "retomar" ser uma ação possível.
- **A tecla do dono retoma.** O Relay corta quem conduz antes de repassar a tecla. O que o terminal do dono manda sozinho (respostas a consultas, foco, mouse e tamanho) não conta: sem essa distinção, abrir a janela já retomaria.
- **O corte é no servidor, entre uma tecla e outra.** O control plane confere o controle a cada mensagem e, ao cortar, espera a que está passando. Bloqueio, saída do time, política, prazo, suspensão e fim da sessão passam por ali.
- **Uma rota e um canal próprios** (`/shared-sessions/{id}/control`), como em acompanhar. Não há anexo, mudanças, preview nem variáveis por eles, e o tamanho da tela continua o do dono.
- **Os commits e MRs dizem que outra pessoa conduziu.** A partir da primeira tecla dela, a sandbox fica marcada: `Driven-By` nos commits, uma frase no rodapé dos MRs e comentários e o e-mail na auditoria do push. A primeira tecla é gravada antes de ser repassada; se o banco não responde, ela não passa.
- **A auditoria diz quem, quando e por que acabou**, e nunca o que foi digitado.
- **Token de API não dá nem recebe o controle.**

## Alternativas consideradas

- **Trocar a conta de git enquanto a pessoa conduz:** o shell continuaria alcançando a do dono, e a troca daria uma segurança que não existe.
- **Filtrar comandos:** um terminal recebe teclas, e não comandos. Qualquer filtro se contorna com um script.
- **Os dois digitando ao mesmo tempo:** as teclas se misturam na mesma linha, e um Enter do dono enviaria o que a outra pessoa escreveu.
- **Deixar conduzir sem o dono:** seria emprestar a conta. Para isso existe [passar adiante](0027-passar-adiante.md), em que cada um usa a sua.
- **Marcar só os commits feitos durante o controle:** quem conduziu pode deixar um arquivo mudado ou um processo rodando que só vira commit depois.
- **A pessoa pedir o controle:** mais um aviso a que o dono responderia sem pensar. Fica para quando fizer falta.

## Consequências

- **Dar o controle é confiar.** O que a pessoa leu ou fez não se desfaz ao retomar. A tela diz isso antes, e ao fim sugere conferir o trabalho e trocar o que a sandbox alcança.
- **A pessoa pode deixar algo para depois**, como um processo em segundo plano, que segue com as contas do dono. Retomar corta as teclas, não o que já começou.
- **A tecla com que o dono retoma cai sobre o que houver na linha.** O Enter é a exceção: o Relay não o repassa, porque ele enviaria o que a pessoa escreveu e não mandou. Vale também nos 15 segundos depois de a conexão dela cair. O botão **Retomar o controle** não digita nada.
- **O Relay guarda o último controle de cada sessão**, e não só a conexão: a tecla do dono, ou a saída dele, o encerra mesmo com a pessoa desconectada por um instante. O control plane lê esse fim na conferência seguinte e, antes dela, a volta da pessoa é recusada.
- **O que parece resposta automática do terminal não chega à sessão.** Não dá para saber quem escreveu aqueles bytes, e repassá-los sem a marca daria a um cliente próprio um jeito de digitar sem constar.
- **Tela aberta não prova que há alguém olhando.** O Relay confere que o navegador do dono responde, e não que ele está ali. Desde o [ADR 0055](0055-dono-ausente-e-relay-antigo.md), o controle também acaba quando o dono passa um tempo sem usar a plataforma.
- Trocar o blueprint encerra o controle e leva o registro de quem digitou para a sandbox nova.
- A marca não sai da sandbox. É informação, e não prova, como as outras do [ADR 0019](0019-autoria-do-agente-no-git.md): quem tem um shell pode apagá-la do commit. O rodapé e a auditoria são do servidor.
- As conexões ficam na memória do control plane e do Relay. Reiniciar o control plane encerra os controles; a pessoa continua vendo.
- A restauração de um backup encerra os controles em aberto e mantém a marca.
- Sandboxes criadas antes deste recurso têm um `agentd` que não o conhece: nelas, só dá para acompanhar, e dar o controle é recusado com o motivo.
