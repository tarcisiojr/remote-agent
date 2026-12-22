# 0017 — Repositórios permitidos

- **Status:** Aceito; ampliado pela [ADR 0022](0022-contas-de-codigo-do-time.md), em que a conta de time tem a lista própria
- **Data:** 2026-12-22

## Contexto

Quem conecta uma conta de código entrega à plataforma tudo o que o token alcança: qualquer repositório podia virar sandbox, gatilho ou agendamento. O alcance da conta ([ADR 0012](0012-varias-contas-de-codigo.md)) só ajuda a escolher entre contas. Faltava a pessoa, o time e a organização dizerem onde os agentes trabalham.

## Decisão

- **Três listas, e valem todas juntas:** da organização, do time do recurso e da conta. Cada uma é "todos" ou "só estes", e nenhuma amplia a outra. "Só estes" com a lista vazia recusa tudo, e o valor ausente no código também: um esquecimento fecha, não abre.
- **A entrada é `servidor/caminho`** de um repositório ou grupo, comparada por segmento, sem diferenciar maiúsculas e com a porta fora do padrão. É a mesma comparação do alcance da conta.
- **Uma função só decide**, no pacote `controlplane`, e é ela que entrega a conta a quem vai usar a credencial. Um caminho novo não consegue a conta sem passar pela decisão. A recusa é um erro tipado, com o nível e quem pode mudar.
- **A conferência é no uso, não só na criação.** Retirar um repositório vale no próximo clone ou push pela plataforma, comentário, evento ou execução, inclusive para a sandbox que estava sendo criada. O trabalho de ninguém é apagado.
- **O que já existe fica em "todos".** Na conta nova, a API exige a lista, para ninguém abrir tudo sem dizer.
- **Quem muda:** o administrador, na organização e nos times; só o dono, na conta. O administrador vê quantidades do que é afetado, não nomes de recursos pessoais.
- **Pedido incompleto é recusado:** a lista vai inteira, com `all` e `only`.
- **Trocar uma lista leva a que se viu** (`previous`). Se outra já está em vigor, a resposta é 409: sem isso, o segundo administrador a salvar reabriria o que o primeiro fechou.
- **A leitura anônima pelo git da plataforma segue as listas da organização e do time.** Ela não usa a conta, então a lista da conta não entra.

## Alternativas consideradas

- **Usar o alcance da conta como permissão:** mudaria o acesso de quem já o preencheu só para desempatar.
- **Curinga ou expressão regular:** um erro de digitação libera mais do que a pessoa queria, e ninguém percebe.
- **Conferir só ao criar:** a sandbox e o gatilho antigos continuariam com acesso ao que foi retirado.
- **Apagar o que perde o repositório:** o trabalho da pessoa sumiria por uma mudança que pode ser desfeita.
- **Deixar por conta do token:** no GitLab, um token pessoal alcança tudo o que a pessoa alcança.

## Consequências

- A lista controla a credencial, a abertura de trabalho e o git que passa pela plataforma, não a rede. O git só passa por ela quando a sandbox tem um repositório e o dono tem uma conta no servidor dele; nos outros casos vai direto e depende dos destinos liberados.
- Com a lista da organização ou do time fechada, as dependências públicas do mesmo servidor precisam estar nela.
- A entrada é o endereço, não a identidade do repositório. Se ele muda de nome ou de grupo, o endereço novo só vale quando entra na lista, e o antigo continua valendo para quem o guardou: o servidor pode redirecioná-lo para o novo.
- Um blueprint salvo não guarda a origem, e a cópia que acelera sandboxes não guarda o time: a retirada impede as novas, mas não apaga o blueprint, e a cópia só sai antes do prazo normal se a organização ou todas as contas da pessoa naquele servidor recusam, e depois de 1 hora sem uso.
- Na lista da conta, um grupo pode ter ponto no nome (`acme.io/api`). Por isso, só o servidor da conta é lido como servidor; o endereço de outro precisa do `https://` para ser recusado.
- Um endereço com caminho codificado ou com `..` só passa onde a lista é "todos".
- Conectar uma conta com lista tem dois passos: a busca precisa do token já guardado, então a conta nasce fechada.
- As contas de time, quando existirem, terão a lista própria. As políticas de segurança da organização podem reunir estas regras com as demais.
