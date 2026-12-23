# 0050 — Preview numa sessão compartilhada, com endereço próprio e corte na hora

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O [ADR 0042](0042-mudancas-e-anexos-no-convite.md) deixou o preview de fora do convite. Quem revisa junto quer abrir a aplicação, e não só ler o diff. Mas ela roda dentro da sandbox do dono, com tudo o que a sandbox alcança, e executa o código do agente no navegador de outra pessoa. Um WebSocket ou um download também continua aberto depois da conferência.

## Decisão

- **Uma permissão a mais, para uma pessoa e uma porta.** O dono escolhe a porta entre as que estão abertas. Nenhum convite ganha isso sozinho, e trocar a porta derruba quem estava na anterior.
- **A regra `sharing.preview` vem desligada.** O time só a fecha. Ela também depende de `sandbox.preview`: onde o dono não abre o próprio preview, ninguém abre o de um convite. Sem domínio de preview na instalação, não há o que oferecer.
- **O endereço é outro: `<convite>-<porta>.<domínio>`.** É uma origem separada da do dono: cookies e armazenamento de um não aparecem no outro. O endereço não diz qual é a sandbox.
- **O endereço não funciona se repassado.** Quem chega sem o cookie vai à plataforma, que confere se o convite é daquela pessoa. O link que ela devolve serve uma vez, em até um minuto, a quem o usar primeiro. O navegador o gasta assim que o recebe; só quem o copiasse antes disso entraria no lugar da pessoa.
- **O que se confere é a visita, e não cada pedido.** Os pedidos e WebSockets de um login vivem dentro de uma conexão registrada, como a da tela (ADR 0021). O que encerra o acesso cancela a visita, e tudo cai com ela, inclusive a escrita para um navegador que não lê. A resposta cortada é abortada, para não parecer inteira.
- **Sem o banco, nada novo abre.** O que já estava aberto espera por uma confirmação e fecha em cerca de um minuto e meio.
- **A aplicação não sabe quem a usa.** Não recebe cookies da plataforma, o endereço de rede da pessoa nem o id do convite, também no `Referer` e no `Origin`.
- **A página de um preview não usa o de outro.** Os endereços são vizinhos, e o navegador mandaria o cookie. No do convite, o pedido que parte de qualquer outra página é recusado. No do dono, o que parte de um convite ou de outra sandbox: as portas da mesma sandbox podem se chamar. Quando o navegador esconde a origem (`Origin: null`), só passa o que ele diz ser do próprio endereço. Abrir um link numa aba continua podendo.
- **Os cookies da plataforma ganham o prefixo `__Host-`** quando há HTTPS: o do login, o da ida ao provedor de login e o dos previews. O navegador recusa um cookie assim com `Domain`, e um preview não consegue mais plantar um no lugar do verdadeiro.
- **A resposta da aplicação perde o que alcançaria os vizinhos,** no preview do dono e no do convite: o `Domain` dos cookies, os cookies com nome da plataforma, `Clear-Site-Data` e as respostas intermediárias (1xx).

## Alternativas consideradas

- **O mesmo endereço do dono, com outro cookie:** as duas pessoas dividiriam a origem, e um service worker ou cookie de uma alcançaria a outra.
- **Um endereço secreto, sem login:** funcionaria para quem o recebesse, e apareceria no histórico e nos registros.
- **Conferir o banco a cada pedido:** uma página faz centenas, e ainda assim um WebSocket passaria sem nova conferência.
- **Todas as portas de uma vez:** abriria também o que o dono não lembrou que está no ar, como um painel de banco.
- **Só leitura, barrando `POST`:** muitas aplicações leem por `POST` e mudam por `GET` ou WebSocket. Prometeria um limite que não existe.

## Consequências

- **A pessoa age na aplicação como o dono agiria.** Se ela apaga dados ou chama serviços com as credenciais da sandbox, quem está no convite também consegue. A tela diz isso ao ligar.
- **Vale o que responder na porta.** Se o agente troca o programa, a pessoa passa a ver o novo.
- **O que a página já guardou no navegador fica lá.** Um service worker pode continuar mostrando uma cópia, sem alcançar mais a sandbox.
- **Um script de preview ainda grava cookies comuns no domínio pai,** com `document.cookie`, e os outros previews os recebem. A plataforma não lê nenhum com HTTPS, mas uma aplicação pode se confundir. O remédio é um domínio só para previews, incluído na [Public Suffix List](https://publicsuffix.org/): o navegador passa a tratar cada endereço como um site.
- **No preview do dono, um pedido sem `Origin` passa.** Uma imagem, um quadro ou um link numa página vizinha ainda faz um `GET` com o cookie dele, sem ler a resposta. Barrá-lo quebraria aplicações que usam mais de uma porta. Uma aplicação que muda dados por `GET` fica exposta a isso.
- No preview do dono, param de funcionar um formulário de uma porta para outra com `Referrer-Policy: no-referrer` e a chamada feita por um quadro isolado (`sandbox`), porque não dizem de onde vêm.
- **Sem HTTPS, como no ambiente local, não há o prefixo,** e o nome dos cookies fica sem essa proteção.
- **Na atualização, todos entram de novo uma vez,** porque o nome do cookie do login mudou. Ao entrar, o login antigo daquele navegador é encerrado.
- Uma aplicação que dependia de um cookie com `Domain`, dividido entre duas portas, deixa de tê-lo.
- Uma visita sem nenhum pedido acaba em 30 segundos e é conferida de novo no próximo.
- Usar o preview não conta como uso: a sandbox suspende por ociosidade como antes.
- A auditoria guarda quem ligou, desligou e abriu, com a porta, e não o que foi visto.
- A restauração de um backup apaga os convites, e com eles esta permissão.
