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
| De reserva de um gatilho | Sim | Quando uma tarefa a pega |
| Do [revisor de código](revisor-de-codigo.md) | Só as chaves que o agente declara, das que valem em todos os repositórios, e nem elas num fork | Nunca |
| De [teste de blueprint](manutencao-dos-blueprints.md) | Nunca | Nunca |

Ao [passar um trabalho adiante](compartilhar-sessao.md#passar-adiante), nenhuma variável vai junto. A sandbox nova recebe as da outra pessoa.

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
| Está na lista, mas o agente não a vê | A sessão abriu antes da mudança: abra outra |
| Aparece como **Sem valor** | O cofre não confirmou a gravação ou a exclusão. Salve de novo ou remova |
| Uma nota ou um perfil é recusado por ter o valor de uma variável | Tire o valor do texto. Das do time, só contam as que parecem segredo |
| Sumiram depois de restaurar um backup | As de time e as de repositório [não voltam](backup.md): guarde-as de novo |

Guardar e remover ficam na auditoria, com o nome e o repositório, sem o valor: `secret.put` e `secret.delete` nas suas, `team.variable_put` e `team.variable_delete` nas do time.

As decisões e a tabela completa de casos estão no [ADR 0039](../adr/0039-variaveis-por-time-e-repositorio.md).
