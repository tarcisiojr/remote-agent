# 0052 — O GitHub App instalado como robô do time

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

A conta de um time ([ADR 0022](0022-contas-de-codigo-do-time.md)) é um usuário de robô com um token colado: dura meses, alcança tudo o que o usuário alcança e alguém precisa lembrar de trocá-lo. A [ADR 0044](0044-conectar-contas-por-oauth.md) trouxe o GitHub App para as contas das pessoas e deixou a instalação para depois.

Com a chave do App, a plataforma pede ao GitHub um token de uma hora para uma instalação, limitado a repositórios e permissões. Isso traz dois riscos novos. O App alcança **todos** os repositórios da instalação, também os que o maintainer do time não alcança. E a chave vale por todas as instalações.

## Decisão

- **É uma conta de time com outra credencial.** `auth` ganha `installation`. O id não muda ao trocar o token pelo App, e tudo o que aponta para a conta segue. Vale só para times: a pessoa continua publicando como ela mesma.
- **Quem escolhe a instalação prova que administra cada repositório.** A prova é feita com a conta pessoal dela, conectada pelo mesmo App, que o GitHub responde repositório por repositório. O número da instalação não é segredo e não prova nada. A prova se repete para cada repositório que entra na lista e em cada confirmação. Isto não é uma opção: afrouxá-la entregaria a um maintainer repositórios de outros.
- **A prova é do repositório, e não do nome.** A conta guarda o número que o GitHub dá a cada um, e o token é pedido por ele. Se o endereço passou a ser de outro, ou se o repositório mudou de nome, o uso nele para até alguém provar de novo. Seguir a mudança de nome sozinho pouparia uma confirmação, mas a lista da conta passaria a dizer um endereço e valer para outro.
- **A lista é de repositórios, um a um.** Nem grupo nem "todos", porque um repositório criado depois entraria sem prova.
- **Um token por repositório e por operação.** Cada método do conector declara as permissões de que precisa, e um teste cobra que nenhum fique sem declarar. O token vive em memória, é pedido de novo quando falta pouco e nunca entra na sandbox.
- **O pedido de token não é de quem o fez.** Outros do time esperam por ele: a desistência de um não o interrompe nem pausa a conta, e a lista é conferida de novo quando chega a vez dele.
- **Nos quadros, quem limita é a plataforma.** A permissão de Projects é da organização, e o GitHub não diz que ela se limita ao repositório do token. A conta por App só usa os projetos ligados ao repositório, em toda operação que recebe um quadro.
- **Quem usa a conta recebe uma referência, e não um token.** O conector a troca pelo token certo na hora de falar com o GitHub. Assim, nenhum código no caminho tem um token para guardar por engano, e a referência não vale nada fora do processo.
- **A chave é conferida ao salvar e fica no cofre.** O nome do App vem do GitHub, e não do que alguém digitou.
- **O App não comanda, em time nenhum.** Uma instalação pode servir a vários times, e o que o App escreve num repositório chega aos gatilhos de todos.
- **Só o que o GitHub diz da instalação para a conta:** suspensa, removida ou com o App renomeado. O repositório tirado dela para só o uso nele. A chave recusada e a rede são passageiras, com uma pausa entre as tentativas.
- **Um backup restaurado traz as contas paradas**, até alguém confirmar cada uma.

## Alternativas consideradas

- **Um token da instalação inteira, reaproveitado:** menos pedidos ao GitHub, mas um erro numa operação alcançaria todos os repositórios.
- **Confiar no papel de maintainer do time:** ele é dado na plataforma, e não no GitHub.
- **Aceitar quem só escreve no repositório:** quem escreve não decide quais robôs entram nele. No GitHub, é quem administra que instala um App.
- **Receber o webhook do App** (`installation`, `installation_repositories`): avisaria na hora, mas exige um endereço público e outro segredo. A conferência no uso responde o mesmo, mais tarde.
- **Criar o App por um manifesto:** pouparia passos do cadastro. Fica para depois.
- **Um equivalente no GitLab:** o token de acesso de projeto ou de grupo já é um robô com papel e validade, e já pode ser colado. Não há o que inventar.

## Consequências

- Um maintainer sem conta pessoal conectada pelo App não cadastra o robô.
- Quem provou e depois deixou de administrar o repositório não derruba a conta: ela é do time, e outra pessoa pode mudá-la.
- A chave do App passa a ser o segredo mais valioso do cofre. O guia pede um App privado, só da organização.
- Cada operação nova faz até dois pedidos a mais ao GitHub na primeira vez em cada hora. O limite é da instalação e é dividido pelos times que a usam.
- O PR é do App: quem pediu o trabalho pode aprová-lo. O [guia](../operations/robo-por-github-app.md) diz como exigir outra pessoa.
- Uma versão anterior da plataforma não conhece essas contas: voltar atrás exige o backup de antes da atualização.
- Uma falha no conector ainda alcançaria os projetos de toda a organização, porque o limite deles não está no token. Quem não usa o quadro não deve dar essa permissão ao App.
- Os testes usam um GitHub simulado. A documentação do GitHub não diz de que permissão um App precisa para resolver uma conversa do PR: é preciso conferir. Falta provar com o real: os limites de uso, a aceitação de permissões novas e o Enterprise Server.
