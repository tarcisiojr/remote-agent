# Contas de código do time

Uma conta de time é um usuário de robô do GitLab ou do GitHub que os membros usam nas sandboxes do time. Ninguém vê o token, e quem não tem conta própria já consegue clonar, publicar e abrir MR. As contas de cada pessoa continuam valendo: veja [repositórios liberados](repositorios.md).

> **Isto amplia o acesso.** Quem entra no time passa a ler e publicar nos repositórios da lista, mesmo sem acesso a eles com a conta dele. A plataforma não compara o acesso do robô com o de cada pessoa.

## Ligar

As contas de time nascem desligadas. Quem administra a plataforma as liga em **Configurações → Times → Organização**, em **Os times podem ter contas de código**. Cada time pode recusar, em **O time usa contas de código próprias**, mas não ligar contra a organização.

**Uma conta de time pode alcançar todos os repositórios** é outra opção, também desligada. Sem ela, toda conta de time tem uma lista. Se você a desligar depois, as contas que estavam em "todos" param até alguém escolher os repositórios.

## Criar o robô

1. No GitLab ou no GitHub, crie um **usuário só para o time**. Não use a conta de uma pessoa: tudo o que o time publicar sairia com o nome dela.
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

Gatilhos, agendamentos e as sandboxes que eles abrem ainda usam só contas pessoais.

O MR ou PR diz a pedido de quem foi feito, e os commits levam as [linhas do agente](autoria-no-git.md), nas sessões abertas com ela. Com uma conta de time, isso vale mesmo que a organização tenha desligado essas marcas. O push que abre um MR por opção do git (`git push -o merge_request.create`) é recusado, porque sairia sem elas.

## Blueprints

O que a conta do time leu é do time. Se a sandbox usa ou já usou uma, mesmo que depois tenha trocado para a pessoal:

- o blueprint salvo fica nesse time, e a tela não oferece outra opção;
- só quem é do time agora cria sandboxes com ele ou o duplica. Quem sai perde o uso, até dos que criou, e o time continua com eles;
- o que o agente cria sozinho continua só do dono da sandbox, e também para de servir se ele sair;
- quem já saiu não salva blueprint de uma sandbox assim.

A conta de uma sandbox não pode ser trocada enquanto ela está sendo criada.

## Trocar o token

Edite a conta e informe o novo. Se for do mesmo usuário, nada muda para quem a usa. Se for de outro usuário ou servidor, a tela pede confirmação, porque o trabalho do time passa a sair com outro nome.

## Quando alguém sai do time

O próximo clone, fetch, push ou MR com a conta do time é recusado, mesmo numa sandbox ligada. Voltar ao time não religa sozinho: a pessoa escolhe a conta de novo.

O que ela já clonou continua na sandbox dela. Se isso for um problema, um maintainer pode apagar a sandbox enquanto ela está no time.

A conta é do time: ela continua se quem a cadastrou sair.

## Apagar

A tela mostra antes as sandboxes que usam a conta e de quem são. Elas param de falar com o repositório até o dono escolher outra; a plataforma não escolhe sozinha.

**Revogue o token também no servidor de código:** apagar aqui só o tira do cofre. O que o robô já abriu continua lá, no nome dele. Apagar o time apaga as contas dele.

## O que o membro vê

O nome da conta, o usuário, o servidor e os repositórios liberados. Não vê quem a cadastrou nem os repositórios que o token alcança fora da lista: eles não aparecem na busca nem numa mensagem.

Num grupo grande, a busca pode não mostrar todos os liberados, e também não avisa. Colar o endereço do repositório sempre funciona.

## Na auditoria

Procure `team.connection_create`, `team.connection_update` e `team.connection_delete`, com a lista por extenso, e `organization.update` e `team.update` para as opções. Cada push e MR feito com uma conta de time leva a conta e o time.

## Quando algo é recusado

| A mensagem diz que | Quem resolve |
|---|---|
| as contas de time estão desligadas | Quem administra a plataforma |
| a conta do time não está liberada para o repositório | Um maintainer, no botão **Repositórios** |
| é preciso conectar ou escolher outra conta | O dono da sandbox. A conta foi apagada, ou ele saiu do time |

A decisão e os limites estão na [ADR 0022](../adr/0022-contas-de-codigo-do-time.md).
