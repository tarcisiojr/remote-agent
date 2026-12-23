# 0037 — O destino de um time segue a sandbox, e o nome completo se pede pela recusa

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

Um destino de fora da organização só podia ser liberado a um blueprint ([ADR 0029](0029-rede-por-blueprint.md)). O registry ou o git de um time serve a vários blueprints, e quem usa um blueprint comum não é, em geral, do time.

E um serviço da empresa liberado só por curinga é recusado ([ADR 0032](0032-endereco-dos-destinos-liberados.md)), sem que a pessoa tenha como pedir o nome completo.

## Decisão

O alcance de uma sandbox é:

> ((organização ∪ liberado ao blueprint ∪ liberado ao **time da sandbox**) ∩ lista do blueprint) ∩ limite guardado

A API dos agentes fica de fora da conta, como antes.

| Sandbox | Alcança o destino liberado ao time? |
|---|---|
| Do time | Sim |
| Pessoal de um membro, ou de outro time | Não |
| Do time, com um blueprint cuja lista não o inclui | Não: o time não fura a lista |
| Do time, com um limite guardado que não o inclui | Não |
| Que saiu do time, ou cujo dono saiu, foi desativado ou virou auditor | Não, em até 20 segundos |

- **O time é lido a cada pergunta do proxy**, e nunca copiado para a sandbox. Por isso nenhuma mudança exige reiniciar.
- **Um pedido só.** O pedido e a liberação são de um blueprint ou de um time, na mesma tabela, com os mesmos prazos, avisos e resposta de quem administra.
- **Qualquer membro pede e vê.** Só quem administra a rede decide e encerra. O agente e os tokens de API, não. O banco amarra o pedido à participação no time: sair apaga os pedidos da pessoa. A liberação é do time e fica.
- **Sandboxes de teste e de reserva** seguem a mesma regra, pelo time gravado nelas. O teste de um blueprint feito com a conta de quem não é do time roda sem os destinos dele: pode falhar, mas não abre nada. Uma reserva feita antes de o gatilho mudar de time não é usada.
- **O nome completo se pede a partir da recusa.** O servidor só aceita o pedido se o proxy recusou aquele nome, por essa causa, em alguma sandbox da própria pessoa, mesmo que o pedido venha da tela do time. É dessa prova que vem o destaque "leva à rede interna" para quem aprova. Um curinga não responde a esse pedido.
- **Nome completo liberado a um blueprint ou a um time conta como nome exato** do ADR 0032. O que só está na lista de um blueprint continua não contando.

### O agente não amplia

O agente pode trocar de blueprint sozinho e escolher o das próximas sandboxes. A comparação entre os dois blueprints passa a:

- **distinguir o nome completo do curinga que o cobre**, porque só o primeiro abre a rede interna. O limite guarda à parte os nomes completos que quem administra liberou (`network_limit_exact`): no meio dos destinos, um nome que só está na lista do blueprint pareceria liberado. Um limite anterior a essa marca não tem nenhum;
- **olhar todos os times que têm liberação**, e também a sandbox sem time: dentro de um time, dois blueprints podem parecer iguais só pelo que ele tem.

Apagar um blueprint com lista deixa a lista como limite das sandboxes dele. Os nomes completos do time delas continuam valendo; os do blueprint acabam com ele.

Ao salvar uma sandbox como blueprint, só vai para a lista o que a organização ou o blueprint de origem alcançam agora. O que vinha de um time, mesmo já encerrado, fica de fora: mais gente vê o blueprint.

### Conexões abertas

O proxy lembra se a conexão só abriu por causa do nome completo, isto é, se o endereço é da rede interna e a faixa não foi declarada. Ela é cortada quando o nome deixa de estar liberado, mesmo que um curinga ainda o cubra.

## Alternativas consideradas

- **Lista do time que também restringe:** seria uma segunda lista fechada para compor e explicar. Quem quer restringir já tem a do blueprint.
- **Maintainer aprova dentro do time:** o teto é da organização, e quem o amplia é quem responde por ele.
- **Valer para toda sandbox de quem é do time:** o destino acompanharia a pessoa a trabalhos que o time não vê.
- **Copiar os destinos para a sandbox ao criá-la:** ela ficaria com os do time antigo ao mudar.
- **A pessoa declarar que o nome é interno:** quem aprova confiaria no que o pedido diz.

## Consequências

- Uma sandbox com limite guardado não ganha o que o time receber depois: crie outra.
- A troca de blueprint compara o que vale naquele momento. Se os dois blueprints têm o mesmo destino com prazos diferentes, a sandbox não ganha limite e passa a seguir o prazo do novo, que pode ser maior.
- Se uma sandbox trocada pelo agente mudar de time depois, ela segue o alcance do blueprint novo no time novo, dentro do limite, se houver um.
- O destaque só aparece quando o proxy já viu o endereço. Um nome que a organização não libera de jeito nenhum é recusado antes do DNS: se ele levar à rede interna, quem aprova não é avisado, como já era no pedido por blueprint.
- Restaurar um backup apaga também as liberações e os pedidos dos times.
