# 0064 — Gravar sessões, com o conteúdo só para quem gravou

- **Status:** Aceito
- **Data:** 2026-12-24

## Contexto

Quando uma sandbox é apagada, o que aconteceu no terminal some. Rever ajuda a entender um erro, ensinar e lembrar uma decisão. Mas a conversa com o agente é sensível, e a plataforma já promete que quem administra não entra no terminal de ninguém. Uma gravação guarda exatamente isso, por semanas, e a sandbox que a produz é hostil.

## Decisão

- **Desligada de fábrica, e cada pessoa escolhe em cada sessão.** A organização permite, o time só restringe, e ninguém grava por outra pessoa. Não há "gravar sempre", nem para tarefas autônomas: seria a primeira regra a produzir conteúdo sensível sem alguém decidir na hora.
- **Só a saída do terminal.** As teclas não são gravadas: levariam senhas que a tela não mostra. O formato é o asciicast v2, aberto e legível sem a plataforma.
- **Só quem gravou abre, baixa e apaga.** `ReadRecording` não tem exceção para administrador nem maintainer, e um token de API não alcança nenhuma rota. Quem administra vê dono, data, duração e tamanho. A lista não traz a sandbox, a sessão nem o id, porque os títulos contam o trabalho e o id levaria à auditoria. A auditoria, como em toda ação, diz a sandbox e a sessão, mas não o título nem o conteúdo. Para apagar, encurta o prazo.
- **Ninguém é gravado sem aviso.** O aviso sai pela mesma conexão da tela, antes de o gravador começar. Não há confirmação de leitura: avisado é quem tem uma página que declara, ao abrir a tela, que mostra o aviso, e a quem ele foi entregue. Se a entrega falha, a tela fecha e reconecta já avisada. A página aberta desde antes deste recurso não declara nada: a tela dela fecha enquanto a sessão grava, com o pedido de recarregar, e a mesma página volta a servir quando a gravação para. O servidor manda sempre o estado do momento, um aviso por vez a cada pessoa: um atrasado não desfaz o seguinte.
- **O gravador é mais um espectador**, na conexão que já serve a quem acompanha. O Relay e o `agentd` não mudam, a sandbox não sabe que é gravada, e um gravador lento perde trechos em vez de segurar o terminal.
- **O Postgres guarda, em blocos cifrados.** Já existe em toda instalação, tem transação para os limites e apaga junto com a conta. O cofre não é feito para megabytes. Um volume prenderia o control plane a um nó, e o armazenamento de objetos seria um serviço novo.
- **Uma chave por gravação, cifrada por outra que só existe no cofre.** Cada bloco é autenticado com o id da gravação e a posição dele: um trocado de lugar, ou de outra gravação, não abre. Sem cofre, não se grava.
- **Os segredos conhecidos saem antes de cifrar**, com um filtro que segura o fim de cada pedaço enquanto ele puder ser o começo de um valor. A sandbox só recebe um valor novo depois de o filtro conhecê-lo. Se a lista não puder ser conferida por um minuto, a gravação para. Um token quebrado em várias linhas é apagado inteiro, porque a quebra não o encerra; em troca, a primeira palavra da linha de baixo pode sumir.
- **A procura guarda impressões, e não os valores.** Só os primeiros 16 caracteres de cada um ficam num autômato; o resto vira 8 bytes a cada 16. É uma por pessoa, e não por gravação, com teto de memória. Acima dele, não se grava: gravar sem procurar seria pior, e procurar sem teto deixaria uma pessoa derrubar o control plane.
- **Uma gravação aberta não segura a partida.** A plataforma atende primeiro e retoma depois. A que não consegue continuar em um minuto para, e a que perdeu um trecho não continua.
- **O que a tela não mostra não é gravado.** Só passam as sequências de texto, cor, cursor e apagar. Links, título, área de transferência e perguntas ao terminal saem ao gravar, e o reprodutor, por garantia, não obedece a nenhum.
- **O prazo conta do começo e nunca estica.** Encurtá-lo vale para as que existem; aumentá-lo, só para as próximas. A pessoa gravou sabendo de um prazo.
- **O backup não as leva.** Uma apagada ou vencida voltaria com a restauração, e a chave no pacote anularia a cifra.
- **A gravação é da pessoa, e não da sandbox.** Sobrevive à sandbox, não vai com o trabalho passado adiante e some com a conta. Se a sandbox muda de time, a gravação em andamento para: a regra que valia era a do outro.

## Alternativas consideradas

- **Gravar no `agentd`:** a sandbox guardaria, e poderia alterar, a própria gravação, e saberia que está sendo gravada.
- **Gravar no Relay:** ele não tem banco nem cofre, e não conhece segredos nem regras.
- **Cifrar com uma chave que só a pessoa tem:** ninguém da instalação leria. Mas perder a senha perderia tudo, o login por provedor não tem senha, e cada navegador precisaria da chave.
- **Deixar quem administra abrir com um motivo registrado:** quebra a promessa do terminal, e a auditoria só contaria depois.
- **Um autômato com todas as letras dos valores:** era a primeira versão. Com 150 certificados de 8 KB, ocupava 1,8 GB por gravação.
- **Apagar os segredos ao reproduzir:** o valor já estaria no banco, e uma variável trocada deixaria de ser conhecida.
- **Continuar, sem gravar, quando o limite chega:** a pessoa só descobriria o buraco ao rever.

## Consequências

- O banco cresce. O limite da instalação, 10 GB de fábrica, protege o resto da plataforma.
- A limpeza não pega segredos desconhecidos, curtos, cortados, codificados de outro jeito ou com algo desenhado no meio. O painel diz isso antes de gravar.
- Quem opera a instalação e tem o banco e o cofre consegue ler.
- A gravação não prova o que houve: a sandbox controla a própria tela.
- Uma queda perde até uns 5 segundos, e uma reconexão deixa um trecho sem gravar.
