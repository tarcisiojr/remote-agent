# 0013 — Tokens de API pessoais, negados por padrão

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

A API só aceitava a sessão do navegador. Automatizar exigia copiar um cookie, que vale para tudo o que a pessoa faz, não diz de onde veio na auditoria e não se revoga sozinho. Também faltava uma descrição da API que uma ferramenta pudesse ler.

## Decisão

- **O token é de uma pessoa e age como ela.** As permissões são as do momento do pedido, e os escopos só as reduzem. `Can` exige os dois: a regra de `authz.go` e o escopo de `scopes.go`.
- **Tudo é negado por padrão.** Cada rota declara na tabela (`api/routes.go`) os escopos que aceita; sem declarar, recusa tokens. A ação fora de `actionScopes` também. Um teste compara cada rota com uma lista escrita à mão.
- **O que dá acesso duradouro ou amplia poder fica no navegador:** terminal, anexos, preview, credenciais, os próprios tokens, pessoas, times e configurações da plataforma, a aprovação do que um agente propôs e a troca da conta de código de uma sandbox, gatilho ou agendamento, que é escolher outra identidade. Ao criar, o token escolhe entre as contas da própria pessoa, como na tela.
- **Desligados até o administrador ligar.** A organização também define a validade máxima, contada da criação. As duas regras são conferidas a cada pedido, então valem na hora para os que já existem, sem apagar nenhum.
- **Quem entra por um provedor externo precisa entrar de tempos em tempos.** A plataforma só fica sabendo do que mudou no provedor (a saída, o papel novo) quando a pessoa entra. Sem um login nos últimos 30 dias, o token para, e entrar de novo o reativa. A organização muda o prazo, e 0 desliga a exigência. As contas com senha não precisam: são bloqueadas na própria plataforma.
- **Redefinir a senha de uma pessoa apaga os tokens dela**, na mesma transação: quem tinha a senha vazada pode ter criado um. Quando a própria pessoa troca a senha, os tokens ficam, e a tela oferece apagá-los.
- **Ler não inclui o fim da tela das sessões.** Pode haver um segredo impresso nela, então ela vai só com `sandboxes:write`.
- **Restaurar um backup apaga os tokens.** A cópia não sabe quais foram revogados depois dela.
- **No banco fica o SHA-256.** O valor tem 256 bits sorteados, então um hash rápido basta: não há o que adivinhar. O prefixo `rat_` deixa detectores de segredos e os nossos registros o reconhecerem.
- **Com o cabeçalho do token, o cookie não conta.** Um token recusado é 401, e nunca se completa com a sessão.
- **A especificação OpenAPI 3.1 sai da mesma tabela** e dos tipos Go dos corpos e respostas. O arquivo é versionado. Os testes da API conferem com a especificação os pedidos e as respostas que exercitam, e a suíte falha se uma rota não tiver nenhuma resposta conferida. Ficam de fora as três que o Relay responde: o terminal, encerrar sessão e enviar anexo.

## Alternativas consideradas

- **JWT:** dispensaria a consulta ao banco, mas revogar, desligar e rebaixar deixariam de valer na hora.
- **Conta de serviço:** o dono dos recursos, da credencial de código e do login do agente é uma pessoa. Fica para uma demanda própria.
- **OAuth 2.0 para aplicativos de terceiros:** resolve outro problema, o de um aplicativo pedir acesso a muitas pessoas.
- **Escrever a especificação à mão, ou gerá-la de comentários:** as duas envelhecem sem ninguém notar.
- **Escopo "tudo":** cômodo, e seria o mais usado.

## Consequências

- Uma rota nova entra na tabela de `routes.go` e numa das listas de `tokens_test.go`; sem isso, o teste falha.
- Cada pedido com token faz duas consultas a mais ao banco. O último uso é gravado no máximo a cada cinco minutos.
- `sandboxes:write`, `triggers:write`, `schedules:write` e `blueprints:write` bastam para fazer um agente agir com as contas da pessoa. O escopo limita a API, não o que o agente faz na sandbox.
- Alongar a validade máxima devolve a validade a tokens que ela tinha encurtado, até a data escolhida na criação.
- **Quem sai do provedor de login mantém o token por até 30 dias** (ou o prazo da organização), com o papel do último login. Bloquear a pessoa na plataforma corta na hora.
- Ao atualizar uma instalação em uso, só quem está com o navegador aberto tem a data do último login. Os outros entram uma vez antes de um token deles valer.
- O token sai do banco ao ser revogado. A auditoria guarda o ID e o nome.
- O que a plataforma executa depois em nome da pessoa (o agendamento na hora marcada, o gatilho) aparece na auditoria sem o token que o criou; a criação aparece com ele.
