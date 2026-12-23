# 0040 — O agente corrige o CI do próprio MR, com tentativas contadas, e o pipeline é conferido por fora

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

Uma tarefa autônoma abre um MR, o CI falha, e ninguém conta ao agente. Uma pessoa copia o erro para um comentário. Dá para automatizar, com três riscos: um laço que gasta sem fim, um log escrito por terceiros que chega a um agente com acesso ao código, e um agente que deixa o CI verde tirando o teste.

O caminho de levar uma mensagem à sessão de uma tarefa já existe: é o dos comentários.

## Decisão

- **É uma opção do gatilho de repositório**, desligada, com o número de tentativas. Só acompanha o MR que a plataforma abriu, no branch da tarefa.
- **O webhook só adianta a consulta.** O estado, a ponta do branch, os jobs e o log são lidos na API com a conta do gatilho. Sem webhook, uma consulta periódica, cada vez mais rara, faz o mesmo.
- **Uma linha por MR no banco**, com gravação condicional. A tentativa é contada antes de o agente saber da falha e só volta se é certo que nada foi digitado. Na dúvida, fica gasta.
- **A entrega é a dos comentários**, com uma condição a mais: ninguém usa a sessão. Onde o agente informa se está livre, a sandbox confere a linha vazia na hora; nos outros, a tela precisa estar fechada e parada.
- **O log vai por uma ferramenta, não pelo terminal.** O aviso digitado só tem texto da plataforma. O log chega limpo, cortado, sem o que parece credencial e entre marcas.
- **A plataforma compara a definição do pipeline** do commit que falhou com a de cada commit seguinte e para se mudou, mesmo com o CI verde. A organização pode permitir a mudança.
- **A mesma falha é reconhecida por uma impressão** do nome do job, do passo e do fim do log, sem números.
- **Parar é definitivo naquele MR.** Conta-se uma vez, no MR e ao dono. Os nomes dos jobs não vão ao comentário, que pode ser público: só os links.
- **As regras são políticas**: a organização define, o time só restringe, e a mudança vai para a auditoria.

## Alternativas consideradas

- **Digitar o log no terminal:** é longo, e um texto de terceiros viria no lugar de uma instrução da pessoa.
- **Confiar no corpo do webhook:** quem tem o segredo dele forjaria uma falha, e o evento de um commit antigo valeria como atual.
- **Recusar o push que muda o pipeline:** a política de push olha branches, e não arquivos, e isso impediria uma tarefa legítima de mexer no CI. Conferir depois da falha pega o caso que importa.
- **Reexecutar o job que falhou:** esconde teste instável e exige permissão de escrita no CI.
- **Reabrir a contagem quando a pessoa comenta:** daria mais automação, e um laço possível entre pessoa, agente e CI. O comentário continua funcionando como sempre.

## Consequências

- O token do GitHub precisa de mais uma permissão, de leitura. Sem ela, só a correção fica parada.
- O agente ainda pode afrouxar um teste no código: a plataforma só confere o pipeline. A revisão de uma pessoa continua necessária.
- Um arquivo de CI incluído de outra pasta não é conferido.
- Nenhum filtro acha toda credencial num log. O que passar chega ao agente.
- Num agente que não informa se está livre, a falha espera pelo menos um minuto.
- Os dois servidores foram testados com serviços simulados; faltam contas reais.
