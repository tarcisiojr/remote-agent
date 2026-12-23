# 0038 — A auditoria sai por arquivo e pelos webhooks, e os registros ganham prazo

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

A auditoria só se lia na tela. Quem responde por segurança precisa dela no próprio sistema, e quem responde por privacidade precisa dizer por quanto tempo cada registro fica. Os [webhooks de saída](0015-webhooks-de-saida.md) já têm fila, assinatura, novas tentativas e proteção contra endereços internos.

## Decisão

- **Dois caminhos, um formato.** O arquivo JSON Lines e a entrega contínua trazem o mesmo evento, com o mesmo `id`, derivado do id do registro. Quem perdeu entregas completa com o arquivo, sem duplicar.
- **A entrega é um evento dos webhooks** (`audit.recorded`), só no alcance da organização. Ele entra na fila na mesma transação do registro: ou os dois existem, ou nenhum.
- **72 horas de tentativas**, contra 24 dos outros eventos: um fim de semana cabe. O que se perde fica marcado no webhook, com o período, e vira um registro e um aviso à administração, no máximo um por dia por webhook. Os dois primeiros entram na transação que encerra a entrega: uma queda no meio não os separa.
- **Um registro da auditoria só sai da fila entregue ou contado como perda.** Nem a limpeza do histórico nem um desligamento por falhas o descartam.
- **Parar a cópia deixa rastro nela.** O registro da mudança entra na mesma transação, antes dela, e sai para o destino antigo com o que já estava na fila, mesmo que as regras de agora não o aceitem mais. São só registros de antes da mudança, para quem já os recebia. A exceção é quem perdeu a administração: a esse nada mais sai. O webhook apagado some da tela na hora, e do banco, com o segredo, quando a fila dele acaba.
- **O detalhe só sai se a ação está classificada** como aberta, a mesma lista que a tela usa. O nome da sessão também não sai. Uma ação nova sai sem o detalhe até alguém decidir.
- **Exportar tem ação e escopo próprios** (`audit:export`): baixar a história inteira é mais do que ler a tela. Um token pode fazê-lo, porque a carga periódica é o uso principal. A exportação é registrada antes do primeiro byte.
- **Os prazos são da organização** e de fábrica não mudam nada. O mínimo da auditoria é da instalação, e não da tela. Nenhum token muda prazos.
- **A limpeza apaga e registra na mesma transação**, em lotes, e confere em cada um se os prazos ainda são os que leu. Quem aumenta um prazo no meio da limpeza é atendido no lote seguinte.
- **Tarefas e revisões de código encerradas são apagadas de verdade**, e só as que não têm mais sandbox. Os pedidos de rede respondidos seguem o prazo da auditoria, e só ele: também dizem quem pediu e quem decidiu. A tela deixa de mostrá-los em 30 dias.
- **Uma tarefa com MR aberto fica**, quando o banco sabe dele. Só o quadro do gatilho guarda isso, porque o vínculo com o MR some com a sandbox. Nos outros casos, a tarefa nova da mesma issue é instruída a continuar do branch que já existe.

## Alternativas consideradas

- **Encadear os registros por hash:** cada um levaria o hash do anterior. Toda gravação da auditoria, que hoje acontece junto com quase toda ação, entraria numa fila única. A retenção apaga o começo da corrente. E quem altera o banco recalcula os hashes: sem uma âncora fora dele, a corrente não prova nada. A cópia num sistema de outra equipe resolve o mesmo problema.
- **Um conector para cada SIEM, uma fila ou um armazenamento de objetos:** um segundo sistema de entrega para manter. O webhook assinado serve a todos, com um programa no meio quando preciso.
- **Liberar a auditoria no webhook do time:** ela conta o que acontece em outros times.
- **Apagar conversas e anexos por prazo próprio:** eles vivem no disco da sandbox, que já tem prazo.

## Consequências

- Cada registro faz uma consulta a mais, a dos webhooks da organização, na mesma transação.
- Pausar o webhook, ou desligar os webhooks da organização, ainda abre um buraco, agora contado dos dois lados: no webhook, enquanto dura, e no destino, com o registro da parada e o período na volta. O arquivo o preenche.
- Quem desliga os webhooks por causa de um destino comprometido ainda entrega a ele a auditoria que estava na fila, de até 72 horas. Para cortar na hora, bloqueie-o na rede da instalação.
- Quem controla o servidor ou a rede ainda silencia a cópia. O guia recomenda alertar por silêncio no destino.
- O webhook para se quem o criou deixa a administração. O aviso diz isso.
- Toda ação está em `openDetails` ou em `closedDetails`. Um teste lê o código e falha se uma nova ficar fora das duas.
- Uma restauração de backup guarda tudo até alguém definir os prazos de novo, se havia prazos salvos. Sem eles, continua valendo o padrão.
