# 0027 — Passar o trabalho adiante pelo branch e por um resumo

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

Trabalho muda de mão: alguém sai de férias, ou outra pessoa conhece melhor aquele código. O [ADR 0021](0021-compartilhar-sessao.md) previu um nível para isso, depois de [sugerir](0025-sugerir-na-sessao.md): a outra pessoa continua numa sandbox dela.

A sandbox não pode simplesmente trocar de dono. A pasta pessoal tem o login e o histórico do agente. A de trabalho tem arquivos que o git ignora, como um `.env`, e o que foi lido com a conta do dono, que a outra pessoa talvez não alcance.

## Decisão

- **Vão o branch já enviado ao git, o título da sandbox e um resumo escrito. Nada mais.** O código chega pela conta de quem recebe e pelas regras de repositório de sempre. O resumo é um texto que o dono revisa. O título dá nome à sandbox nova e aparece no aviso; o agente pode tê-lo escrito, e por isso a tela o mostra antes. A conversa, as contas, as variáveis e o disco ficam.
- **As duas pessoas aceitam.** O dono oferece a uma pessoa, pelo nome, e nada é criado antes de ela aceitar. Ao aceitar, nasce uma sandbox **dela**, pela mesma função que cria qualquer outra, com as contas, os limites e o blueprint dela. A do dono continua como estava, e só dele.
- **A sandbox diz o que falta enviar, e a dúvida conta como falta.** O que só existe nela pede confirmação. Um branch que o servidor de código não tem bloqueia, porque não haveria o que clonar. O control plane lê isso de novo ao receber a oferta, e recusa se o branch ou o commit mudaram desde que o dono olhou.
- **A oferta se apaga.** A tabela só tem as que esperam resposta. Aceitar, recusar, cancelar, vencer (7 dias), sair do time e a política apagam a linha, e o texto vai junto. A auditoria conta o que houve, sem o texto. Assim não há estados a manter nem resumos esquecidos no banco.
- **Aceitar apaga a oferta e cria a sandbox na mesma transação.** Dois cliques não criam duas, e um limite estourado não gasta a oferta.
- **Quem pode receber é quem poderia ser convidado a ver.** É a mesma função dos convites: o que é de um time só vai a quem é dele, e quem administra só recebe pelo nome. Uma segunda regra abriria brecha entre as duas.
- **As marcas de time acompanham.** A sandbox nova herda de que times são o conteúdo e as contas da original, porque o resumo pode citar o que eles leram. As marcas só restringem: não dão conta nem acesso a ninguém. Se a original é de um time, a nova fica nele.
- **O resumo entra na sessão por escolha de quem recebe.** É texto de outra pessoa rodando com as contas dela. O servidor o identifica como informação, e não ordem, e pede ao agente que espere instruções. O navegador só pede "com o resumo"; o texto nunca vem dele.
- **Vale para qualquer agente.** O resumo é a primeira mensagem, que o cadastro do agente já diz como entregar. Para o que não recebe uma, a tela mostra o texto para copiar.

## Alternativas consideradas

- **Copiar o disco:** levaria o trabalho não enviado, mas também logins, segredos e arquivos que a pessoa não poderia ler. Uma busca por credenciais só acha as que têm formato conhecido.
- **Enviar o que falta num branch automático:** publicaria arquivos que ninguém olhou, talvez num repositório aberto.
- **Levar a conversa com o agente:** pode ter um segredo em qualquer ponto, é grande demais para revisar, e cada client a guarda de um jeito.
- **Trocar o dono da sandbox:** tudo o que está nela mudaria de mão junto.
- **Oferecer ao time, e o primeiro que aceitar leva:** ninguém saberia quem ficou com o trabalho, e "as duas pessoas aceitam" exige saber quem são.

## Consequências

- **O que já está no branch vai**, inclusive um segredo que alguém tenha commitado: ele já está no git.
- **Procurar segredos no resumo e no título é uma ajuda, não uma garantia.** São recusados os formatos conhecidos e os valores das variáveis salvas do dono. A tela pede a revisão.
- **O código do branch roda com as contas de quem aceita**, como ao clonar qualquer repositório. A tela diz isso antes. O resumo pode ter um pedido hostil: a pessoa o lê inteiro, como texto puro, e escolhe se usa.
- **O estado do git vem da sandbox do dono.** Ela informa também o endereço do `origin`, sem credencial, e a oferta é recusada se ele não for o repositório gravado: num fork, a pessoa receberia outro código com o mesmo nome de branch. Se a sandbox mentir, o pior que acontece é o clone falhar ou trazer outro branch do mesmo repositório: o repositório é o que a plataforma gravou.
- A plataforma só descobre no clone que a conta da pessoa não lê o projeto. A sandbox nasce sem o código, o agente é avisado do motivo, e o dono pode oferecer de novo.
- Um blueprint salvo com o workspace de outro repositório não recebe o branch. A escolha automática também pode cair num blueprint salvo. A tela avisa nos dois casos.
- **Trocar o blueprint de uma sandbox cria outra no lugar.** A oferta dela acaba, e o resumo recebido não a acompanha.
- As duas pessoas podem ficar no mesmo branch. O git recusa o envio que apagaria o da outra.
- Sandboxes criadas antes deste recurso não sabem dizer se o branch foi enviado, e não passam adiante. O trabalho pode ser enviado e continuado por uma sandbox nova.
- Nenhuma oferta volta de um backup: uma cancelada valeria de novo.
