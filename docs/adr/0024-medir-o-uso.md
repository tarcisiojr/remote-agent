# 0024 — Medir o uso em trechos, gravados junto com cada mudança

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

Quem hospeda a plataforma precisa saber quem a usa, quanto trabalho passa por ela e quanto recurso as sandboxes reservam. Quotas e orçamento por time dependem dos mesmos números. Até aqui só havia o estado de agora: apagada a sandbox, não restava registro de quanto tempo ela ficou ligada.

A auditoria registra o que as pessoas fizeram, mas não serve de medida: não diz os recursos, não vê o que a plataforma faz sozinha em todos os casos, e o texto dela muda sem aviso.

## Decisão

- **A medida é um trecho:** um intervalo em que a sandbox ficou ligada com o mesmo time, a mesma origem (pessoa, tarefa ou reserva) e os mesmos recursos. Mudou um deles, o trecho termina e começa outro. Assim nada do passado é reescrito.
- **O trecho é gravado na mesma transação da mudança de estado.** Não há como a sandbox ligar sem o trecho abrir, e um índice único impede dois abertos. O preço é que uma falha ali desfaz a mudança.
- **Sem chave estrangeira:** o histórico sobrevive à exclusão da sandbox, do gatilho e do time.
- **Conta o reservado, não o consumido.** É o que ocupa a máquina e o que uma quota limita, e não exige coletar métricas de cada sandbox.
- **Uma batida por minuto** diz até quando a plataforma esteve no ar. Ao voltar de uma queda, a sandbox que continua ligada conta inteira, e a que parou termina na última batida. Num backup restaurado, todos os trechos terminam nela.
- **Só totais, nunca por pessoa.** Cada um vê o próprio uso. O de um time é do maintainer, do auditor e do administrador, sem os dias na resposta. Isso é discrição, não proteção: quem vê o time monta a série por dia ou por hora consultando um período por vez, e num time pequeno isso equivale a ver quando a pessoa trabalhou. Um período mínimo não impediria, porque a diferença entre duas janelas dá o mesmo. Os nomes não saem nem na API nem no CSV.
- **Consulta direta, sem tabela de resumo,** com até 92 dias por vez. Os dias dependem do fuso de quem olha, e um resumo pronto serviria a um fuso só. O começo de cada dia é calculado no Go e enviado ao banco, então dias de 23 ou 25 horas saem certos.
- **400 dias guardados,** apagados em lotes. É dado sobre pessoas: fica o bastante para comparar com o mesmo mês do ano anterior, e não mais.
- **Um escopo de token próprio,** `usage:read`. Quem já deu `audit:read` a um programa não passa a dar o uso também.

## Medição

Um milhão de trechos em 400 dias, de 500 pessoas e 40 times, no Postgres 17 num container local. Tempo da resposta inteira para 90 dias, o melhor de três:

| Alcance | Tempo | O que o banco faz (`EXPLAIN ANALYZE`) |
|---|---|---|
| Organização | 0,29 s | Índice pelo fim do trecho: lê os 225 mil do período, em paralelo, e não o milhão |
| Time | 0,05 s | Índice por time |
| Pessoa | 0,02 s | Índice por pessoa |

Para repetir: `RA_TEST_USAGE_ROWS=1000000 go test ./internal/controlplane/pgstore -run Volume -v`, com `RA_TEST_DATABASE_URL`.

## Alternativas consideradas

- **Deduzir da auditoria:** falta o recurso e o que não passa por ela, e um texto alterado mudaria a conta.
- **Amostrar o estado a cada minuto:** simples, mas perde o que dura menos que isso e cresce mesmo sem ninguém usar.
- **Gravar em segundo plano, fora da transação:** uma queda entre as duas gravações deixaria a conta errada sem ninguém saber.
- **Usar as métricas do Prometheus:** é opcional, guarda poucos dias e não sabe de times nem pode dizer quem vê o quê.
- **Mostrar por pessoa a quem administra:** o painel viraria controle de produtividade, e um número de horas ligada não mede trabalho. Se um dia for preciso, será opção da organização, desligada de fábrica, auditada e avisada às pessoas.
- **Esconder times pequenos:** não protege, porque o valor sai por diferença com o total. O guia avisa que não é anonimato.

## Consequências

- Todo caminho novo que muda o estado, o time ou os recursos de uma sandbox precisa acertar o trecho. A suíte de contrato roda nos dois stores e compara os trechos abertos com as sandboxes ligadas; `StartUsage` repara a diferença ao subir.
- Quotas por time podem somar os mesmos trechos.
- O que veio antes da instalação não aparece.
- Acima de alguns milhões de trechos em 90 dias, um resumo por hora passa a valer a pena.
