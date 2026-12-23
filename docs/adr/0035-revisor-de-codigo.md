# 0035 — O revisor de código lê numa sandbox sem poder publicar, e a plataforma comenta por ele

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

Os agentes escrevem código e abrem MRs. Falta um que revise os de qualquer pessoa. O problema central é a origem do texto: um MR traz código, título e descrição de terceiros, que podem conter ordens para o agente, e o de um fork pode vir de qualquer pessoa da internet.

A revisão também não pode atrapalhar quem trabalha: repetir comentários a cada push, travar o merge ou deixar um status vermelho.

## Decisão

- **O revisor é uma opção do gatilho de repositório.** Usa a conta, o agente, as instruções e a lista de quem aciona que o gatilho já tem, e vem desligado.
- **A sandbox só lê.** É descartável, recusa push, fica fora da lista da pessoa e só tem na rede os destinos do agente. Não recebe variáveis da pessoa, só as chaves que o cadastro do agente declara.
- **O agente entrega, a plataforma publica.** Ele tem duas ferramentas: `read_change` e `submit_review`. A plataforma confere o formato, as linhas e a quantidade, tira ações rápidas e menções e comenta com a conta do gatilho. Funciona com qualquer agente que fale MCP.
- **Um fork não recebe segredo algum**, nem o login do agente, e só é revisado a pedido de quem administra o repositório, conferido no servidor de código na hora. A organização pode levar o login ao fork; o time só pode recusar.
- **Uma linha no banco por MR do repositório**, com gravação condicional. É ela que impede duas revisões da mesma versão, mesmo com dois gatilhos, e guarda os comentários para a seguinte atualizar.
- **Só comentários avulsos.** A API de reviews do GitHub, que aprova e pede mudanças, não é usada. Se o repositório exige conversas resolvidas para mesclar, ou se não dá para saber, tudo vai no resumo. O que não vale mais, ou ficou aberto de antes da exigência, tem a conversa resolvida na revisão seguinte, se a conta puder.
- **Falha vira texto, nunca status.** O resumo diz o que houve e que isso não impede o merge.
- **O pedido é gravado antes de o servidor ser consultado.** Quem lê a mudança, confere quem pediu num fork e tenta de novo, com espera crescente, é a fila.
- **Sem lugar, a revisão espera e não falha.** A conta é a da criação, da pessoa e do time, e é feita antes de ler a mudança: esperar não gasta tentativa nem chamadas ao servidor de código. A que espera a verba só sai da fila quando a soma do gasto dá certo, e o motivo fica na tela, não no MR, que pode ser público.
- **Os limites são políticas** (diff, tempo e comentários): a organização define, o time só diminui, e a mudança vai para a auditoria.

## Alternativas consideradas

- **Deixar o agente comentar com a conta:** mais simples, mas um texto no MR poderia fazê-lo aprovar, mesclar ou avisar a empresa inteira.
- **Pedir ao agente a revisão em JSON na saída do terminal:** dependeria do formato de cada client.
- **Um sistema próprio de automação para revisões:** duplicaria webhook, conta, lista de quem aciona e limites.
- **Aprovar ou pedir mudanças:** dá à máquina o papel de uma pessoa. Fica fora desta entrega.
- **Levar o login do agente ao fork por padrão:** faria o recurso funcionar mais, mas entregaria o login a código de um desconhecido.

## Consequências

- Sem a opção da organização, um agente que precisa de login não revisa forks; o PR recebe um aviso.
- **Numa mudança que não é de fork, o login do agente está na sandbox**, na pasta que as outras sandboxes da pessoa também usam. Um agente enganado poderia lê-la ou alterá-la. A rede fechada reduz o risco, mas não o elimina: **o comentário publicado é também um canal de saída**. O agente pode pôr nele o login codificado, e quem lê o MR o recebe. A plataforma recusa as chaves que ela mesma entregou, como são ou em base64, e esconde os formatos conhecidos. É uma mitigação, não uma barreira: outra codificação passa, e o login guardado em arquivo ela não conhece. Um login separado, só para leitura, depende de cada client.
- O agente pode ser convencido a dizer que está tudo certo. A revisão dele não substitui a de uma pessoa.
- Cada revisão ocupa uma vaga de sandbox do dono do gatilho, e do time dele, conta no orçamento do time ([ADR 0033](0033-quota-e-bloqueio-por-time.md)) e gasta o modelo da conta dele.
- Os dois servidores foram testados com serviços simulados; faltam contas reais.
