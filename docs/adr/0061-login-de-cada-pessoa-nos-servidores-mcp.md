# 0061 — Login de cada pessoa nos servidores MCP

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O cadastro de servidores MCP ([ADR 0051](0051-servidores-mcp-pela-plataforma.md)) usa uma credencial fixa: do lado do servidor, todos são a mesma conta. Muitos servidores remotos só aceitam o login de cada pessoa, por OAuth, como pede a [especificação MCP de 2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization).

O login traz três riscos novos. O token age em nome de uma pessoa. O endereço em que ela vai pôr a senha é indicado por um servidor de fora. E uma sandbox pode ser conduzida por outra pessoa, ou rodar sem ninguém.

## Decisão

- **O token não chega à sandbox.** Ele fica no cofre, e o control plane o acrescenta ao pedido, como já faz com os cabeçalhos. O que o servidor repete volta como `***`.
- **Quem cuida do servidor aprova o endereço de login.** O teste mostra o que o servidor indicou, e nada funciona antes da aprovação. Se ele passa a indicar outro, ninguém se conecta até uma nova. Antes de sair da plataforma, cada pessoa vê o endereço em que vai autorizar.
- **A descoberta é a da especificação:** RFC 9728 no servidor MCP, e RFC 8414 ou OpenID Connect no de login. São pedidos a endereços de fora: só HTTPS, com a trava de rede dos servidores MCP, até 256 KB e 10 segundos. Só uma leitura segue redirecionamento, até três, e na mesma origem. Um pedido com código, token ou segredo não segue nenhum.
- **O pedido leva** PKCE com S256, `state` de uso único preso à pessoa e à sessão do navegador, endereço de retorno fixo e `resource`. Na volta, o emissor é conferido antes de o código ir a algum lugar.
- **A plataforma se cadastra sozinha** no servidor de login, pelo documento dela (se a instalação disser que ele é alcançado da internet) ou pelo cadastro automático (RFC 7591). Sem nenhum dos dois, quem cuida informa um client.
- **Vale sempre o login do dono da sandbox, e só para ele.** Se outra pessoa conduz ou já conduziu a sandbox, ele para ali: não dá para saber de quem é cada pedido. Um trabalho passado adiante usa o login de quem recebe. É a regra das variáveis da pessoa.
- **Tarefas sem ninguém por perto** pedem três permissões: a do servidor, a da pessoa, que nasce desligada, e a regra das variáveis pessoais nas tarefas (`sandbox.taskVariables`).
- **A conexão é de um endereço e de um servidor de login.** Mudar qualquer um dos dois, ou o client, a desfaz. Desligar o servidor, bloquear a pessoa ou fechar a regra corta na hora, sem apagar.
- **A renovação é uma por vez** em cada conexão. O token novo vai ao cofre antes de ser usado. Se o cofre falha, ele fica em memória e a gravação é repetida, porque o anterior já não vale.
- **A regra `profiles.mcpLogins` nasce desligada** na organização. O time só a restringe.

## Alternativas consideradas

- **Deixar o agente fazer o login:** é o que ele faz fora da plataforma. O token ficaria na sandbox, ao alcance de todo comando, e o retorno a `localhost` não chega ao navegador da pessoa.
- **Confiar no endereço que o servidor indica:** um servidor mal-intencionado, ou invadido, levaria as pessoas a uma página de senha falsa.
- **Usar o login de quem conduz:** o pedido chega da sandbox sem dizer quem o digitou.
- **Uma conexão do time:** seria de novo uma conta para todos. Para isso existe a credencial fixa.
- **`private_key_jwt`:** pede uma chave pública alcançável. Fica para quando alguém precisar.

## Consequências

- Sem a conta conectada, o agente recebe o servidor sem ferramentas e com o texto do que a pessoa precisa fazer.
- As autorizações em andamento ficam em memória: se o control plane reinicia no meio, ou a [reserva](0058-reserva-do-control-plane.md) assume, a pessoa começa de novo.
- Uma réplica que perdeu a vez não renova nem grava: os pedidos ao servidor de login passam pela mesma barreira.
- Se o control plane para à força enquanto o cofre está fora, um token recém-renovado se perde, e a pessoa autoriza de novo.
- Não servem os servidores que só seguem especificações antigas, sem os dados da RFC 9728, nem os sem PKCE.
- A descrição das ferramentas pode mudar conforme a conta. Por isso, num servidor destes, só se avisa a que mudou, não a que apareceu.
- O fluxo foi testado com um provedor simulado, e ainda não com um de verdade.
