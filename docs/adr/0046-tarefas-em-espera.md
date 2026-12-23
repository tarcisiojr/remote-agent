# 0046 — Quem espera na fila é conferido na hora de começar, e a vaga alterna entre os gatilhos

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

Desde a 0.3.0, uma tarefa sem vaga ou sem verba espera na fila, às vezes por semanas (ADRs 0014 e 0033). Faltava resolver quatro pontos:

- Ninguém via a fila inteira nem podia tirar algo dela.
- A issue podia ter sido fechada, e o agente começava mesmo assim.
- Um gatilho com cinquenta issues atrasava os outros do mesmo time.
- O gasto do time era somado com a trava de eventos na mão, e um time grande atrasava os avisos de todos.

## Decisão

- **A fila continua sendo o estado da tarefa no banco.** Quem cancela e quem começa disputam a mesma troca condicional de estado, e só um ganha: a tarefa começa inteira ou não começa.
- **A issue é conferida uma vez, na hora de começar**, na API do servidor de código, antes de a tarefa sair da fila. Ela sai sem começar se, depois do pedido, a issue fechou, perdeu a label, saiu da fila do quadro ou ganhou um MR ou PR que a fecha, ou se quem pediu perdeu o acesso. O texto novo vai para o agente.
- **O que já era assim no pedido não conta.** Uma pessoa pode pedir trabalho numa issue fechada ou que já tem um MR.
- **Só um pedido é conferido.** A tarefa que já andava e volta à fila por um aviso da plataforma, como a falha do CI, tem o próprio MR aberto e o cartão em revisão: conferi-la como pedido a cancelaria sempre. Ela guarda que só continua, e espera apenas a vaga.
- **A hora do pedido é a do servidor de código.** Quem fecha a issue com um comentário manda os dois eventos juntos, e o do comentário chega depois: com a hora da chegada, o fechamento pareceria antigo. No mesmo segundo, vale o fechamento. Para o MR de outra pessoa, vale a hora em que a tarefa entrou na fila: comentar depois não diz que alguém o viu.
- **Uma falha do servidor de código nunca descarta a tarefa**, nem um 404: é também o que ele responde a um token sem acesso. Ela fica no mesmo lugar, e a plataforma tenta de novo, cada vez mais espaçado, até o prazo.
- **A vaga alterna entre os gatilhos.** Vai para o que está há mais tempo sem começar nada da fila e, dentro dele, para a tarefa mais antiga. A tela mostra o lugar dentro do gatilho, que só diminui, e não um lugar geral, que mudaria com os outros.
- **O prazo é do gatilho**, de 1 a 90 dias. O padrão é 35: quem ficou sem verba no dia 1 ainda alcança a do mês seguinte.
- **O comentário na issue e o cartão mudam depois da troca de estado.** Um reinício no meio pode calar o comentário, nunca repeti-lo; o cartão que ficou na fila é acertado ao subir. Antes de cada um, a tarefa é relida: quem a pediu de novo nesse intervalo não vê o pedido desfeito.
- **O que volta de um backup espera uma pessoa confirmar.** Depois da cópia, a tarefa pode ter sido feita. Se sair da fila, sai sem comentar e sem mover o cartão.
- **O gasto do time é somado fora da trava de eventos**, uma vez para todos os que perguntam juntos.
- **Revisões e correções do CI aparecem na mesma lista, só para leitura.** Cada motor continua com a fila dele; o comum é o vocabulário dos motivos.

## Alternativas consideradas

- **Uma fila única para tarefas, revisões e correções:** as regras de cada uma são diferentes (a revisão só usa vaga que sobra; a correção espera a sessão livre), e unir os motores traria risco sem mudar o que a pessoa vê.
- **Conferir as issues a cada rodada:** a fila ficaria mais limpa, ao custo de uma consulta por tarefa a cada poucos segundos, até o servidor limitar a conta.
- **Cancelar pelo webhook de issue fechada:** um webhook pode se perder, e a conferência seria necessária do mesmo jeito.
- **Chegada pura, sem alternar:** é a mais simples de explicar, e deixa um gatilho movimentado segurar todos.
- **Falhar toda tarefa em espera ao restaurar:** era o que acontecia. Perdia trabalho que ninguém tinha feito.

## Consequências

- Uma tarefa cancelada tem um estado próprio, `canceled`, e um evento, `task.canceled`. No uso, conta à parte das que falharam.
- Uma issue fechada continua na lista até chegar a vez dela.
- Uma conta que perdeu o acesso ao repositório segura as próprias tarefas até o prazo, sem segurar as outras.
- O agendamento usa o prazo padrão.
- Cancelar uma revisão ou uma correção do CI continua sendo no MR ou no gatilho.
- Um evento que chega no instante em que uma vaga abre ainda pode ocupá-la antes da fila.
- Os dois servidores foram testados com serviços simulados; faltam contas reais.
