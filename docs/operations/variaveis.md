# Variáveis de ambiente

Tokens e configurações de que o agente precisa, guardados no cofre e entregues às sandboxes. Cada variável é de uma pessoa ou de um time, e vale em todos os repositórios ou em um só.

> **O agente consegue ler o valor na sandbox**, e quem conduz uma sessão também. Guarde só o que os dois podem usar, com o menor acesso e a menor validade que servirem.

## Guardar

| Variável | Onde | Quem |
|---|---|---|
| Sua | **Configurações → Variáveis de ambiente** | Você |
| De um time | **Configurações → Times**, no time, em **Variáveis do time** | Maintainers do time e quem administra a plataforma |

Preencha **Repositório** para ela valer só nele, com a URL ou `gitlab.example.com/acme/api`. Vazio, vale em todos. Salvar de novo com o mesmo nome e o mesmo repositório troca o valor.

**Ninguém lê um valor de volta**, nem quem o guardou. Os membros do time veem os nomes; quem cuida delas vê também quem salvou cada valor.

O repositório é o que você escolheu ao criar a sandbox, comparado por inteiro. Clonar outro depois não muda nada, e um grupo não é aceito.

## Quem recebe

| Sandbox | As suas | As do time |
|---|---|---|
| Sua, do time | Sim | Sim |
| Sua, pessoal ou de outro time | Sim | Não |
| De uma tarefa de [gatilho ou agendamento](#nas-tarefas-de-issues-e-agendamentos) | Só as que você escolher; de fábrica, nenhuma | Sim, se for do time |
| De reserva de um gatilho | As que ele deixa | Quando uma tarefa a pega |
| Do [revisor de código](revisor-de-codigo.md) | Só as chaves que o agente declara, das que valem em todos os repositórios, e nem elas num fork | Nunca |
| De [teste de blueprint](manutencao-dos-blueprints.md) | Nunca | Nunca |

Ao [passar um trabalho adiante](compartilhar-sessao.md#passar-adiante), nenhuma variável vai junto. A sandbox nova recebe as da outra pessoa.

### Nas tarefas de issues e agendamentos

Uma tarefa começa sem você, e o texto de uma issue, comentário ou alerta pode influenciar o que o agente faz. Por isso ela não recebe as suas variáveis, a não ser as que você escolher. Em **Configurações → Automação**, cada gatilho e agendamento tem **Suas variáveis**:

| Escolha | O que a tarefa recebe |
|---|---|
| **Nenhuma** | Nada seu. É como todo gatilho ou agendamento novo começa, inclusive uma cópia |
| **Só as que eu escolher** | As marcadas, pelo nome |
| **Todas** | Todas as que valem naquele repositório |

- **Só você muda a escolha e vê os nomes.** Os outros veem se vai nenhuma, alguma ou todas. Um token de API só cria com nenhuma.
- **Tirar uma variável vale também para as sandboxes já abertas**, nas sessões novas, e desfaz a liberação dela ali.
- **Incluir** vale só para as próximas tarefas de um gatilho. Num agendamento, que usa sempre a mesma sandbox, vale também nela, nas sessões novas.
- **As do time não dependem disso:** seguem a regra **Variáveis de time**.
- **Se a chave do agente é uma variável sua**, inclua-a: sem ela, o agente não funciona. A tela avisa qual é.

**Quando falta uma, o agente a pede pelo nome**, e você recebe um alerta. Libere-a ali, ou no menu **…** da sandbox, em **Variáveis**. A liberação vale só naquela sandbox, nas sessões novas, e dá para desfazer. O agente não fica sabendo se você tem a variável.

Os gatilhos e agendamentos de antes desta opção continuam com todas, para nada parar. A tela os marca com **Revisar** até você escolher ou confirmar em **Manter todas**.

### Quando o nome se repete

Vale a primeira que existir:

1. a sua, daquele repositório;
2. a sua, de todos;
3. a do time, daquele repositório;
4. a do time, de todos.

No menu **…** da sandbox, **Variáveis** mostra de onde vem cada uma, sem o valor, e por que a outra não foi usada.

**Cuidado com credenciais em duas variáveis.** Se o time guarda `DB_USER` e `DB_PASSWORD` e você define só `DB_USER`, a sandbox recebe o seu usuário com a senha do time. Defina as duas.

## Quando uma mudança vale

**Só as sessões novas abrem com ela:** a sandbox confere as variáveis antes de abrir cada uma. Uma sessão aberta, ou um processo que já roda, continua com o valor que leu até terminar.

O mesmo vale quando alguém sai do time, a sandbox muda de time ou a regra é desligada: as sessões novas abrem sem as variáveis, e as abertas ficam com o que têm.

Se a plataforma não responde em 3 segundos, a sessão abre **sem as do time**, e o terminal avisa. As suas continuam. Abra outra quando a plataforma voltar.

### Alguém saiu, ou um valor vazou

1. **Troque o segredo no serviço que o criou.** É o único passo que tira o acesso de quem já viu o valor.
2. Salve o novo no lugar do antigo.
3. Abra sessões novas onde ele é usado.

Remover a variável daqui apaga o valor do cofre, mas não o que alguém copiou.

## Regra da organização

Em **Configurações → Segurança**, **Variáveis de time** vem permitida. Quem administra pode proibi-la para todos ou para um time, e um time proibido pela organização não a reabre. Pela API, é `sandbox.teamVariables` ([políticas de segurança](politicas-de-seguranca.md)).

Proibida, nenhuma sandbox recebe as do time e ninguém guarda outra. As que existem continuam no cofre, e dá para removê-las. O perfil **Restrito** a proíbe.

**Variáveis da pessoa nas tarefas** (`sandbox.taskVariables`) também vem permitida, e o time só pode fechá-la. Proibida, nenhuma tarefa recebe as da pessoa, nem as já escolhidas ou liberadas. As escolhas ficam guardadas e voltam a valer se a regra for reaberta. O perfil **Restrito** a proíbe.

## Limites e nomes

- 100 suas em todos os repositórios, mais 50 somando as de cada um; 50 por time. Cada valor tem até 8 KB.
- Letras maiúsculas, números e `_`, sem começar por número.
- Os nomes que a plataforma usa são recusados, como `HTTP_PROXY`.
- **Num time**, também são recusados os que mudam como os programas rodam ou para onde falam: `NODE_OPTIONS`, `LD_*`, `GIT_*`, `PIP_*`, `KUBECONFIG` e parecidos. Eles mandariam na sandbox de cada membro. As credenciais conhecidas passam, como `NPM_TOKEN` e `CARGO_REGISTRY_TOKEN`. Na sua conta, você pode usar todos. A lista não cobre todo programa: dê o papel de maintainer só a quem os membros confiam.
- `NODE_EXTRA_CA_CERTS` não vale quando a plataforma usa um certificado próprio: ela já define esse nome.

### Chaves de agente num time

Uma chave que toma o lugar do login do agente é recusada no time: cada membro passaria a usar, e a gastar, a conta de outro sem perceber. Guarde-a na sua conta.

A chave de um provedor de modelos que o agente apenas soma aos outros é aceita. **O uso de todos os membros é cobrado nela**, e qualquer um deles consegue lê-la na sandbox.

## Se algo não aparece

| O que acontece | O que fazer |
|---|---|
| A tela diz que a sandbox é de uma versão anterior | Crie outra: ela só recebe as suas que valem em todos os repositórios |
| A do time não chega | Confira se a sandbox é do time, no menu dela, e se a regra está permitida |
| A de um repositório não chega | Compare com o repositório da sandbox: servidor, porta e caminho precisam ser iguais |
| A sua não chega à sandbox de uma tarefa | Veja em **Variáveis**, no menu dela, o motivo, e libere-a ali |
| Está na lista, mas o agente não a vê | A sessão abriu antes da mudança: abra outra |
| Aparece como **Sem valor** | O cofre não confirmou a gravação ou a exclusão. Salve de novo ou remova |
| Uma nota ou um perfil é recusado por ter o valor de uma variável | Tire o valor do texto. Das do time, só contam as que parecem segredo |
| Sumiram depois de restaurar um backup | As de time e as de repositório [não voltam](backup.md): guarde-as de novo. As escolhas dos gatilhos e agendamentos voltam como **Nenhuma** |

Guardar e remover ficam na auditoria, com o nome e o repositório, sem o valor: `secret.put` e `secret.delete` nas suas, `team.variable_put` e `team.variable_delete` nas do time. Trocar a escolha de um gatilho é `trigger.variables`, sem os nomes; liberar numa sandbox e desfazer são `sandbox.variable_free` e `sandbox.variable_hold`, com o nome só para o dono.

As decisões e a tabela completa de casos estão no [ADR 0039](../adr/0039-variaveis-por-time-e-repositorio.md); as das tarefas, no [ADR 0049](../adr/0049-variaveis-da-pessoa-nas-tarefas.md).
