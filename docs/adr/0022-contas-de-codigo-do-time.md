# 0022 — Contas de código do time

- **Status:** Aceito; ampliado pela [ADR 0052](0052-robo-por-github-app.md), com o GitHub App instalado no lugar do token
- **Data:** 2026-12-22

## Contexto

Cada pessoa trabalha com as próprias contas de código ([ADR 0012](0012-varias-contas-de-codigo.md)). Um time que tem um usuário de robô no GitLab ou no GitHub precisava passar o token dele de mão em mão, e cada cópia ficava na conta de alguém: trocá-lo exigia avisar todos, e quem saía do time continuava com ele.

Um robô compartilhado também amplia acesso. Ele pode ler e escrever onde a pessoa não pode, e a plataforma não tem como comparar: ela não conhece o alcance da conta de cada um.

## Decisão

- **A conta de time é uma conta de código com outro titular.** Usa a mesma tabela, o mesmo cofre e a mesma função que entrega a credencial. O titular é uma pessoa ou um time, nunca os dois, e o banco garante isso. O token entra uma vez e não volta para ninguém, nem para quem administra.
- **Três pessoas decidem, em ordem.** O administrador permite contas de time na organização, o que nasce desligado, e pode fechar um time. O maintainer ou o administrador cadastra a conta e escreve a lista de repositórios. O membro usa, e só em sandbox posta no time.
- **A lista nasce fechada.** "Todos os que o token alcança" exige outra opção da organização, porque aqui a lista é o que separa o acesso do robô do acesso de cada membro.
- **A conta pessoal vence.** A do time só entra sozinha para quem não tem nenhuma naquele servidor. Se a pessoal existe mas não está liberada, ou se há dúvida entre duas, a plataforma recusa ou pergunta: não passa para o robô. O que já existia sem conta gravada também não passa a usá-lo.
- **O acesso é conferido a cada uso:** a pessoa ainda é membro, o time ainda permite, as três listas ainda liberam. Sair do time corta o próximo clone, fetch, push ou MR, sem reiniciar a sandbox.
- **Quem está fora da lista não fica sabendo.** Para o membro, a busca mostra só o que a lista libera, e a pergunta ao servidor de código sai só dela: nem o resultado, nem um erro, nem uma página a mais dizem que existe outro repositório.
- **O que sai com o robô diz a pedido de quem.** O MR ou PR leva o nome da pessoa, também quando ela o abre pela tela, e os commits levam as linhas do agente. Com o robô, isso não pode ser desligado, porque no servidor tudo aparece com o mesmo usuário. Cada push e MR vai para a auditoria com a conta e o time.
- **A cópia que acelera sandboxes é separada por conta de time**, e só serve a uma sandbox com a mesma conta.
- **O que a conta do time leu é do time.** A sandbox guarda o time cuja conta ela usa ou já usou, e trocar para a conta pessoal não apaga a marca: o conteúdo continua no disco. O blueprint feito dela nasce com a marca, só pode ficar nesse time e só serve a quem é dele agora, inclusive a quem o criou. Vale para salvar, duplicar, trocar de blueprint, reservas, a escolha automática e o que o agente cria sozinho.
- **A conta não muda enquanto a sandbox é criada.** E toda cópia do workspace confere, antes de valer, se a conta ainda é a mesma: sem isso, o que o robô leu poderia ser guardado como pessoal.
- **Num gatilho ou agendamento novo do time, a conta do time vem antes da pessoal.** O trabalho não é de quem o configurou, e com a conta dessa pessoa pararia quando ela saísse. O que já existia não muda de conta, e quem não quer o robô escolhe a sua. Se há dúvida entre dois robôs, a plataforma pergunta.
- **O robô age, mas nunca comanda.** O agente obedece aos usuários das contas pessoais do dono naquele servidor e a quem ele liberou. Um robô nessa lista é ignorado, e o que ele escreve não aciona gatilho nem vira mensagem: senão o agente obedeceria a si mesmo. Um gatilho de repositório que ninguém poderia comandar não é criado, e para se isso acontecer depois. No quadro vale o mesmo para quem move cartões, e o dono precisa de uma conta pessoal no servidor: sem ela, ele leria e moveria, pelo robô, quadros de um lugar em que a plataforma não o conhece.
- **O que sai sozinho diz a pedido de quem e quem autorizou:** quem acionou por último e o dono. Num agendamento, só o dono, porque ninguém pediu na hora.
- **Sem a conta do time, o gatilho para.** Se o dono saiu do time, se a conta foi apagada ou desligada, ou se uma lista mudou, a tarefa não abre, a que está rodando perde o git, a reserva é descartada, e o motivo aparece no gatilho e chega ao dono. A conta pessoal nunca assume. Mudar o agendamento de time exige outra conta.

## Alternativas consideradas

- **Uma pessoa emprestar a conta dela ao time:** tudo sairia com o nome dela, e o acesso acabaria quando ela saísse. Ainda é possível cadastrar o token de alguém, mas a plataforma avisa e pede confirmação quando reconhece a conta.
- **Outra tabela, com outro caminho até o token:** seriam dois lugares para conferir lista, política e pessoa, e o segundo esqueceria alguma.
- **O robô ganhar da conta pessoal:** cadastrar uma conta no time mudaria a identidade do trabalho de quem não pediu.
- **Tentar a pessoal e, na recusa, usar o robô:** a lista que a própria pessoa fechou deixaria de valer, sem ela perceber.
- **Tratar o blueprint como o de qualquer time, que fica com quem o criou depois da saída:** serve para o trabalho da pessoa, mas aqui levaria embora um código que ela só alcançava pelo time.
- **Mostrar na busca o que está fora da lista, desabilitado:** o nome de um repositório privado já é informação.
- **Num gatilho, o robô comandar por ser a conta que age**, como a pessoal faz: qualquer texto que ele publicasse, inclusive o do agente, seria uma ordem.
- **Voltar para a conta pessoal quando a do time falha:** o trabalho mudaria de identidade e de alcance sem ninguém pedir.
- **Herdar o acesso do servidor de código:** a plataforma precisaria do token de todos, ou de permissão de administrador no servidor.

## Consequências

- A lista diz em quais repositórios a plataforma usa o token, não o que ele faz lá dentro. Um robô com papel de administrador publica em branch que seria protegida para o membro: use um usuário próprio, com o papel mínimo de escrita.
- O que já foi clonado fica na sandbox da pessoa depois que ela sai do time, e um push que já começou termina.
- O blueprint salvo com a conta de um time apagado, ou com as de dois times, não serve a mais ninguém.
- O commit diz quem pediu quando a sessão abriu. Se outra pessoa comenta depois, só o MR e os comentários seguintes trazem o nome dela. Pelo mesmo motivo, trocar a conta de um gatilho pela do time não muda as sessões abertas: os commits delas seguem sem `Requested-By`. As linhas entram na sandbox ao criar a sessão, e reabri-la na entrega seguinte interromperia o agente no meio do trabalho.
- Um token de API não altera o que age com a conta do time: por ele, mudar o repositório ou as instruções seria usá-la. Quem automatiza a edição precisa de uma conta pessoal no gatilho.
- Se a conta de um agendamento foi apagada, a plataforma não sabe mais se era pessoal ou do time, e pede outra nos dois casos.
- Um robô de outro time na lista de liberados não é reconhecido: dizer que ele é um robô revelaria a conta desse time.
- A pessoa controla o git da sandbox e pode trocar o autor de um commit. A prova de quem pediu é a auditoria. Um push sem MR não mostra no servidor quem pediu, além do autor do commit.
- Apagar a conta tira o token do cofre, mas não o revoga no servidor. O que o robô abriu continua sendo dele lá.
- Apagar o time apaga antes os tokens das contas dele. Se o cofre está fora do ar, o time não é apagado.
- Uma versão anterior da plataforma não conhece contas sem dono: voltar atrás exige o backup de antes da atualização.
