# Contas de código do time

Uma conta de time é um robô do GitLab ou do GitHub que os membros usam nas sandboxes, nos gatilhos e nos agendamentos do time. Ninguém vê o token, e quem não tem conta própria já consegue clonar, publicar e abrir MR. As contas de cada pessoa continuam valendo: veja [repositórios liberados](repositorios.md).

> **Isto amplia o acesso.** Quem entra no time passa a ler e publicar nos repositórios da lista, mesmo sem acesso a eles com a conta dele. A plataforma não compara o acesso do robô com o de cada pessoa.

## Ligar

As contas de time nascem desligadas. Quem administra a plataforma as liga em **Configurações → Times → Organização**, em **Os times podem ter contas de código**. Cada time pode recusar, em **O time usa contas de código próprias**, mas não ligar contra a organização.

**Uma conta de time pode alcançar todos os repositórios** é outra opção, também desligada. Sem ela, toda conta de time tem uma lista. Se você a desligar depois, as contas que estavam em "todos" param até alguém escolher os repositórios.

## Criar o robô

| Servidor | O robô | Vence? |
|---|---|---|
| GitHub | O **[GitHub App instalado](robo-por-github-app.md)**, sem token. É o mais seguro: cada acesso dura cerca de uma hora e alcança um repositório | Não |
| GitLab | Um **token de acesso de projeto ou de grupo**, com o papel Developer e o escopo `api` | Sim, e a plataforma não o renova |
| Os dois | Um **usuário só para o time**, com o token dele | Sim |

O App tem o [guia dele](robo-por-github-app.md). Com um token:

1. No GitLab, crie o token de projeto ou de grupo. Se ele não existe no seu plano, ou no GitHub sem o App, crie um **usuário só para o time**. Não use a conta de uma pessoa: tudo o que o time publicar sairia com o nome dela.
2. Dê a ele o **papel mínimo de escrita**, só nos projetos do time. No GitLab, é Developer. Mantenha as branches principais protegidas: a lista da plataforma diz onde o token é usado, não o que ele pode fazer lá.
3. Crie o token com a menor validade que você consegue manter. No GitLab, com o escopo `api`; no GitHub, um token fine-grained só com os repositórios do time.
4. Em **Configurações → Times**, abra o time e escolha **Cadastrar conta do time**. Quem faz isso é um maintainer do time ou quem administra a plataforma.
5. Escolha os repositórios. A conta nasce sem nenhum, e a tela diz quantas pessoas ganham acesso.

Em **Permissões**, confira o que o token permite. Cada time tem até 10 contas.

Se o token for de uma conta que alguém já usa como pessoal na plataforma, ela avisa e pede confirmação. O aviso não alcança quem nunca conectou a conta.

## Usar

Ponha a sandbox no time, em **Quem vê**. A conta aparece em **Conta de código**, separada das suas.

| A pessoa | O que a plataforma usa |
|---|---|
| Não tem conta naquele servidor | A do time, se a lista libera o repositório |
| Tem uma conta liberada | A dela. Pode trocar para a do time |
| Tem conta, mas não liberada para o repositório | Nenhuma: a criação é recusada até ela liberar a dela ou escolher a do time |
| Cria uma sandbox só dela | Nunca a do time |
| Tem uma sandbox criada antes da conta do time | A que já usava. Para mudar, **Trocar conta de código** |

O MR ou PR diz a pedido de quem foi feito, e os commits levam as [linhas do agente](autoria-no-git.md), nas sessões abertas com ela. Com uma conta de time, isso vale mesmo que a organização tenha desligado essas marcas. O push que abre um MR por opção do git (`git push -o merge_request.create`) é recusado, porque sairia sem elas.

> **Um [token de API](../development/api-tokens.md) não alcança as contas do time.** A sandbox, o gatilho ou o agendamento criado por ele usa a sua conta pessoal. Sem uma no servidor, só um repositório público funciona. O gatilho ou o agendamento que já age com a conta do time também não pode ser alterado por um token, só apagado; o agendamento, ele ainda pausa e executa como está.

## Gatilhos e agendamentos

Num gatilho ou agendamento **novo** do time, a conta do time vem antes da pessoal, se a lista libera o repositório. O formulário mostra qual vai agir, e o dono pode escolher outra. Se há mais de um robô para o repositório, a tela pergunta. O que já existia continua com a conta que usava; para mudar, escolha a do time na lista de gatilhos ou no formulário do agendamento. Só o dono escolhe a conta. Os maintainers continuam podendo pausar e apagar, conforme as regras do time.

**O robô age, mas não comanda.** Num gatilho de issues e comentários com a conta do time, o agente obedece:

- aos usuários de todas as contas pessoais do dono naquele servidor;
- a quem o dono liberou em **Quem mais pode acionar**.

Se o robô estiver nessa lista, ele é ignorado, e a tela avisa. O que ele escreve nunca aciona um gatilho nem chega ao agente, mesmo com dois gatilhos no mesmo repositório. Se ninguém puder comandar, o gatilho não é criado: conecte a sua conta pessoal ou libere o usuário de alguém. Um alerta de ferramenta e um agendamento não têm esse comando: quem os aciona é o token ou o horário.

No [quadro](trabalhar-pelo-quadro.md), vale o mesmo: o robô lê e move os cartões, mas o movimento dele nunca é uma ordem, nem quando quem move cartões comanda. Para usar o quadro com o robô, o dono precisa de uma conta pessoal no servidor; sem ela, o quadro para e mostra o motivo.

O MR, os comentários e os commits dizem [a pedido de quem foi e quem autorizou](autoria-no-git.md). Se o servidor não diz quem moveu o cartão, sai só quem autorizou.

**O gatilho ou o agendamento para, e não passa para a conta pessoal,** quando:

- o dono sai do time;
- a conta do time é apagada, ou as contas de time são desligadas;
- o repositório sai da lista da conta, do time ou da organização;
- a pessoa dona dele é bloqueada ou vira auditora;
- num gatilho, o dono perde a última conta pessoal e não liberou ninguém.

A tarefa não abre, a que está rodando perde o acesso ao repositório, e as sandboxes de reserva são descartadas. O motivo aparece em **Automação**, e o dono recebe um aviso, no máximo um por dia para cada motivo. Trocar a conta de um gatilho entre a pessoal e a do time também descarta as reservas.

> **Trocar a conta com uma tarefa em andamento:** o push, o MR e os comentários seguintes já saem com a nova. A linha `Requested-By` dos commits é decidida quando a sessão abre, e a que já está aberta segue sem ela. Se isso importa, espere a tarefa terminar antes de trocar.

Para mudar um agendamento de time, ou tirá-lo do time, escolha outra conta: a do time não vai com ele. Quem saiu do time e voltou põe o agendamento de novo nele e pode escolher a mesma conta.

## Blueprints

O que a conta do time leu é do time. Se a sandbox usa ou já usou uma, mesmo que depois tenha trocado para a pessoal:

- o blueprint salvo fica nesse time, e a tela não oferece outra opção;
- só quem é do time agora cria sandboxes com ele ou o duplica. Quem sai perde o uso, até dos que criou, e o time continua com eles;
- o que o agente cria sozinho continua só do dono da sandbox, e também para de servir se ele sair;
- quem já saiu não salva blueprint de uma sandbox assim.

A conta de uma sandbox não pode ser trocada enquanto ela está sendo criada.

## Trocar o token

Para deixar de usar um token no GitHub, passe a conta para o [App instalado](robo-por-github-app.md#trocar-um-token-pelo-app). Para trocar por outro token, edite a conta e informe o novo. Se for do mesmo usuário, nada muda para quem a usa. Se for de outro usuário ou servidor, a tela pede confirmação, porque o trabalho do time passa a sair com outro nome.

## Quando alguém sai do time

O próximo clone, fetch, push ou MR com a conta do time é recusado, mesmo numa sandbox ligada. Voltar ao time não religa sozinho: a pessoa escolhe a conta de novo.

O que ela já clonou continua na sandbox dela. Se isso for um problema, um maintainer pode apagar a sandbox enquanto ela está no time.

A conta é do time: ela continua se quem a cadastrou sair.

## Apagar

A tela mostra antes as sandboxes, os gatilhos e os agendamentos que usam a conta e de quem são. Eles param de falar com o repositório até o dono escolher outra; a plataforma não escolhe sozinha.

**Revogue o token também no servidor de código:** apagar aqui só o tira do cofre. Com o App instalado, apagar encerra os acessos em uso, e não há o que revogar. O que o robô já abriu continua lá, no nome dele. Apagar o time apaga as contas dele.

## O que o membro vê

O nome da conta, o usuário, o servidor e os repositórios liberados. Não vê quem a cadastrou nem os repositórios que o token alcança fora da lista: eles não aparecem na busca nem numa mensagem.

Num grupo grande, a busca pode não mostrar todos os liberados, e também não avisa. Colar o endereço do repositório sempre funciona.

## Na auditoria

Procure `team.connection_create`, `team.connection_update` e `team.connection_delete`, com a lista por extenso, e `organization.update` e `team.update` para as opções. Cada push e MR feito com uma conta de time leva a conta e o time, assim como criar ou alterar um agendamento e trocar a conta de uma sandbox.

## Quando algo é recusado

| A mensagem diz que | Quem resolve |
|---|---|
| as contas de time estão desligadas | Quem administra a plataforma |
| a conta do time não está liberada para o repositório | Um maintainer, no botão **Repositórios** |
| a instalação do App está suspensa, saiu ou não alcança mais o repositório | Um maintainer, com quem administra o repositório: [como resolver](robo-por-github-app.md#quando-a-conta-para) |
| é preciso conectar ou escolher outra conta | O dono da sandbox, do gatilho ou do agendamento. A conta foi apagada, ou ele saiu do time |
| o acesso de quem é dono está bloqueado, ou o papel não deixa usar agentes | Quem administra a plataforma. Ou apague o gatilho e crie outro, com outra pessoa |
| ninguém pode comandar o agente | O dono do gatilho: conecta a conta pessoal dele ou libera alguém |

A decisão e os limites estão na [ADR 0022](../adr/0022-contas-de-codigo-do-time.md).
