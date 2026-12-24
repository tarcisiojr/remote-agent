# Login dos agentes

Você entra na conta do agente uma vez, e o login vale em todas as suas sandboxes. Por isso, uma sandbox comprometida poderia trocá-lo pelo de outra conta, e a próxima trabalharia para quem o trocou: em alguns agentes, a organização da conta distribui configurações que rodam comandos.

**Antes de ligar uma sandbox, a plataforma confere de que conta é o login.** Se mudou, nenhuma sandbox sua liga até você dizer se foi você.

## Quando a plataforma pergunta

Uma faixa no alto da tela diz qual login mudou, e um aviso chega pelo canal que você configurou em **Configurações → Avisos**, se houver um. Clique em **Conferir**, ou abra **Configurações → Login dos agentes**. A tela mostra o id da conta de antes e o da de agora, e como achar o seu no agente.

- **Fui eu: usar esta conta.** A conta passa a ser conhecida. As que você já confirmou continuam valendo: alternar entre elas não pergunta de novo.
- **Não fui eu: apagar o login.** O login é apagado, e você entra de novo na próxima sandbox. Antes, suspenda as sandboxes ligadas que não reconhece: elas já têm o login e podem gravá-lo outra vez. Se a conta trocada não é sua, encerre também as sessões da sua conta no site do agente.

Depois de responder, crie ou retome de novo a sandbox que não ligou. A resposta só pode ser dada no navegador: um token de API, que pode estar com um agente, é recusado.

| Situação | O que acontece |
|---|---|
| Primeiro login | É registrado sem perguntar: não há com o que comparar |
| Mesma conta, ou uma já confirmada | A sandbox liga |
| Login que nunca disse de que conta é | A sandbox liga, e a tela diz que não dá para conferir |
| Outra conta | A plataforma pergunta |
| Login que deixou de dizer de que conta é | A plataforma pergunta |
| Sem login | A sandbox liga, e você entra no agente |
| Não deu para ler o login | A sandbox não liga, e diz por quê |

## Quando não há ninguém olhando

Um gatilho, um agendamento, o [revisor de código](revisor-de-codigo.md) ou a [correção do CI](correcao-do-ci.md) não esperam: a execução termina na hora e diz que o login mudou, sem dizer as contas. O dono recebe um aviso só, quando a mudança aparece. Depois de ele responder, peça de novo.

Num gatilho de time que usa a conta de um robô, quem responde é quem entra na plataforma como o robô.

## O que cada agente permite

| Agente | O login passa de uma sandbox para outra | Dá para conferir a conta |
|---|---|---|
| Claude Code | Sim | Sim, pelos ids da organização e da conta |
| OpenCode | Não: você entra em cada sandbox | Não é preciso |
| Cadastrado com pasta de estado (`stateEnv`) | Sim | **Não.** A tela diz isso |

## O que a plataforma guarda

Só os ids das contas, quando cada login foi conferido e a pergunta em aberto. **O token e a senha nunca são guardados nem registrados.** Quem lê o arquivo é um container da plataforma, sem rede e com o volume só para leitura, e o que sai dele é o id.

A [auditoria](auditoria.md) registra a primeira conta (`agent_login.first`), a troca (`agent_login.changed`) e a resposta (`agent_login.confirm` ou `agent_login.erase`).

## A regra

**Conta do login dos agentes** (`sandbox.confirmLogin`), em **Configurações → Segurança**, vem ligada. A organização pode desligar, e um time pode ligar para as sandboxes dele. Desligada, nada é lido. Ver [políticas de segurança](politicas-de-seguranca.md).

## O que isto não impede

- **Um token de outra conta com o id da sua.** A plataforma lê o id que o agente guardou, e não o confere com o provedor. Quem troca só o token, e mantém o id, passa sem aviso.
- **Uma troca com a sandbox já ligada.** A conferência é feita ao ligar. As sandboxes ligadas usam o mesmo arquivo, e uma troca vale para elas na hora.
- **O uso do seu login.** Uma sandbox comprometida continua podendo usá-lo enquanto ele valer.
- **Uma pergunta a mais.** Se uma versão do agente deixar de guardar o id, a plataforma pergunta, mesmo sem troca.
