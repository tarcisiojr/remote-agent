# 0045 — Prazos e lugares do login no navegador

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O login no navegador valia 12 horas, para todos, e ninguém via onde estava conectado. Uma empresa pode exigir menos, ou que um computador esquecido aberto deixe de valer. E o terminal, que recebe texto o tempo todo, faz uma tela abandonada parecer em uso.

## Decisão

- **Duas regras da organização:** a validade (`login.maxSeconds`) e o tempo sem uso (`login.idleSeconds`). De fábrica, 12 horas e sem limite: nada muda ao atualizar. O código garante os extremos. O time não as tem, porque um login não é de um time.
- **A regra é conferida a cada pedido, e não só ao entrar.** Diminuí-la vale para os logins abertos. Aumentá-la não estica os que já existem: vale o menor entre o prazo de quando a pessoa entrou e o de agora.
- **Só a pessoa conta como uso.** A interface avisa o servidor quando alguém digita, clica, toca ou rola, no máximo uma vez por minuto. Nenhum outro pedido conta, porque o servidor não sabe se há alguém do outro lado.
- **O que está aberto cai com o login:** terminal, sessão compartilhada e preview. Quem encerra acorda a conferência na hora; um prazo que vence é percebido em até 30 segundos.
- **Vencer não para o trabalho.** O agente e o terminal são da sandbox. A tela avisa antes e, depois do login, volta ao mesmo endereço.
- **Do dispositivo fica o mínimo:** o nome do navegador e do sistema, quando entrou e o último uso. O texto completo do navegador, o IP e a localização não são guardados.
- **A administração encerra, mas não vê.** Ela encerra os logins de alguém e fica sabendo quantos eram; os navegadores e os horários são só da pessoa.
- **Entrar de novo no mesmo navegador renova o login,** com outro cookie e outro prazo. Ele continua o mesmo para o que está aberto, e o cookie antigo para de valer. Se quem entra é outra pessoa, o login anterior acaba.
- **O perfil Restrito nunca afrouxa um prazo.** Se a organização já escolheu um menor, ele fica.

## Alternativas consideradas

- **Renovar o login a cada pedido:** uma aba esquecida o manteria para sempre, porque a tela consulta sozinha.
- **Contar o movimento do mouse:** basta esbarrar na mesa.
- **Guardar o IP:** ajudaria a reconhecer um acesso estranho, mas diz onde a pessoa está, e atrás de um proxy costuma ser o mesmo para todos.
- **Encerrar também no provedor de login quando um prazo vence:** isso acontece no navegador da pessoa, que pode nem estar aberto, e a tiraria de outros sistemas.

## Consequências

- Os endereços novos só atendem o navegador, nunca um token de API.
- Uma tela nova que mantém uma conexão aberta precisa prendê-la ao login (`Sessions.Hold`).
- Um script com o cookie da própria pessoa pode fingir uso, até a validade total. O limite sem uso protege uma tela abandonada, e não de quem já tem o cookie.
- Aumentar a validade atrasa o que só se sabe na entrada: o papel e o bloqueio que vêm do provedor, e o login recente que os tokens de API pedem.
- Usar só um preview não conta como uso: com o limite ligado, a pessoa precisa voltar à plataforma de vez em quando.
- Restaurar um backup apaga todos os logins, para não reviver um encerrado.
- Com mais de uma réplica do control plane, um encerramento só acorda a que o recebeu; as outras percebem na conferência seguinte.
