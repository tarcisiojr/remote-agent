# Preço e orçamento

Com um preço para a vCPU·h e o GB·h, o [painel de uso](uso.md) mostra quanto custa o que as sandboxes reservaram, e cada time pode ter uma verba mensal, com aviso antes de ela acabar. Sem preço, nada disso aparece.

**Não é o custo do modelo.** Cada pessoa usa o próprio login no agente, e a plataforma não conhece esse gasto. Também não é a fatura da nuvem.

```
custo = vCPU·h reservadas × preço da vCPU·h + GB·h reservados × preço do GB·h
```

- **Reservado, não consumido:** uma sandbox de 2 vCPU parada custa o mesmo que uma ocupada, enquanto estiver ligada. Suspensa, não custa nada.
- **Fica de fora:** o uso do modelo, o disco (também o das suspensas), a rede, as imagens e a própria plataforma.

## Definir o preço

Em **Configurações → Uso**, no bloco **Preço e orçamentos**, quem administra preenche:

| Campo | O que é |
|---|---|
| Moeda | Texto de até 12 caracteres, como aparece nas telas: `BRL`, `USD`, `créditos` |
| Preço da vCPU·h e do GB·h | De zero a um bilhão; um deles precisa ser maior que zero |
| Fuso | Quando o mês começa, para todos os times |

**Como chegar a um preço:** pegue o custo mensal de um nó e divida metade pelas vCPU·h que ele oferece no mês e metade pelos GB·h. Um nó de 8 vCPU e 32 GB a 1.168 por mês, em 730 horas, oferece 5.840 vCPU·h e 23.360 GB·h: 584 ÷ 5.840 = 0,10 por vCPU·h, e 584 ÷ 23.360 = 0,025 por GB·h. Se os nós nunca ficam cheios, o custo real é maior do que essa conta.

**Sem dinheiro no meio:** com preço 1 para a vCPU·h, 0 para o GB·h e moeda `vCPU·h`, o orçamento passa a ser em horas de processador.

O preço vale para toda a organização, **inclusive para o que já foi usado**: mudá-lo muda o custo dos meses passados. Para guardar o de um mês fechado, exporte o CSV.

**Trocar a moeda** não converte nada: os orçamentos ficam com os mesmos números na moeda nova, e a tela pede confirmação. **Remover o preço** tira o custo das telas e para os avisos; os orçamentos ficam guardados.

## Dar um orçamento a um time

No mesmo bloco, cada time tem uma linha com o gasto do mês e a verba. Só a administração a muda. O gasto recomeça do zero no dia 1, e o que sobra não passa para o mês seguinte.

- As sandboxes que a plataforma deixa prontas para um gatilho, e as do [revisor de código](revisor-de-codigo.md), contam para o time do gatilho.
- Sandboxes sem time não entram em nenhum orçamento.
- O gasto fica com o time em que a sandbox estava na hora.

## Avisos

| Quando | A quem |
|---|---|
| 80% da verba | Os maintainers do time; se não há nenhum, a administração |
| 100% da verba | Os maintainers e a administração |

Cada nível avisa uma vez por mês, pelo canal que a pessoa configurou em **Configurações → Avisos**. Quem não tem canal vê o estado na tela. A conferência é a cada 5 minutos, e quem passa direto de menos de 80% para mais de 100% recebe só o segundo. Mudar o valor do orçamento permite avisar de novo no mesmo mês. Se o time [impede novas sandboxes](#impedir-novas-sandboxes), os dois avisos dizem até quando elas esperam.

**Corrigir o preço pode repetir o aviso.** Mudar o preço ou a moeda, ou remover o preço e defini-lo de novo, recomeça os avisos do mês em todos os times: um preço digitado errado não cala o mês. Mudar só o fuso não os repete.

**De fábrica, o orçamento só avisa:** atingido, criar, retomar e automatizar continuam funcionando.

## Impedir novas sandboxes

Ao mudar o orçamento de um time, marque **Impedir novas sandboxes ao atingir o orçamento**. Com ele atingido:

| O quê | O que acontece |
|---|---|
| O que está ligado | Continua. Nada é desligado nem apagado |
| Criar no time, também ao aceitar um trabalho passado adiante | Recusado, com a data em que volta. Sem time, a pessoa ainda cria |
| Retomar | A pessoa retoma, para salvar o trabalho, e a tela conta que o time já passou |
| Tarefa de issue, comentário ou quadro | Espera na fila e começa sozinha. O motivo aparece em **Configurações → Automação → [Na fila](tarefas-em-espera.md)**, de onde dá para tirá-la, e a issue recebe um comentário só, sem o motivo |
| Alerta de uma ferramenta | Ignorado, com o motivo no gatilho |
| Agendamento | Pulado, com o motivo no gatilho. Se a sandbox dele já está ligada, roda |
| Reserva de gatilho | Não abre |
| [Revisão de código](revisor-de-codigo.md) | Espera na fila e começa sozinha. A que já está lendo termina. O motivo aparece nas últimas revisões do gatilho, e o MR ou PR não recebe aviso |
| [Correção do CI](correcao-do-ci.md) | A falha espera e não gasta tentativa. O motivo aparece na tarefa |
| Teste de blueprint | Espera, sem reprovar a versão. A [atualização automática](manutencao-dos-blueprints.md#atualizar-automaticamente) é pulada, com o motivo |
| Construção de imagem | Continua |

O time volta a criar no dia 1, ou na hora em que a administração aumentar o valor, desmarcar a opção ou tirar o preço ou o orçamento. Aumentar é a saída para quem não pode esperar.

O gasto ainda pode passar da verba, pelo que já estava ligado.

**Marcar a opção com o orçamento já atingido** avisa de novo os maintainers e a administração, uma vez, porque o time para de criar naquela hora.

## Limitar quantas ficam ligadas

**Limite de sandboxes ligadas**, na mesma linha do time, vale para todas as pessoas nele somadas e não precisa de preço. Vazio, não há limite.

- Vale ao criar e ao retomar. Quem tem uma ligada no time pode suspendê-la ali mesmo e seguir; quem não tem espera uma vaga. O maintainer e a administração veem também as das outras pessoas, com o nome do dono, e confirmam antes de suspender uma delas.
- Diminuir o limite não desliga nenhuma.
- As tarefas da automação esperam [na fila](tarefas-em-espera.md) do time, sem segurar as da mesma pessoa em outros times. A vaga alterna entre os gatilhos.
- Reservas, testes de blueprint e revisões de código só usam vaga que sobra, e cedem quando uma pessoa precisa. **Com o limite de 1, nenhum deles abre.**
- O limite de cada pessoa, em **Configurações → Tempos e limites**, continua valendo junto.

## Quem vê o quê

| | Preço e orçamento de todos os times | Orçamento de um time | Custo de uma sandbox |
|---|---|---|---|
| Dono da sandbox | não | não | sim, no menu dela |
| Membro | não | não | não |
| Maintainer | não | só o dos times que mantém | não |
| `auditor` | sim, pela API | todos | não |
| `admin` | sim, e muda | todos, e muda | não |

O custo do próprio uso aparece para cada pessoa e, por divisão, revela o preço: ele não é segredo.

Mudanças de preço, de verba e de limite vão para a auditoria (`budget.price` e `budget.team`), com o valor de antes e o de depois; cada aviso também (`budget.notice`).

## Pela API

Os valores são inteiros em **milionésimos da moeda**: `1500000` é 1,50. As rotas estão em [API REST](../development/api-rest.md#rotas). Um token com `usage:read` lê o preço, os orçamentos e o custo; nenhum token os muda.

## Quando os números surpreendem

| O que aparece | Por quê |
|---|---|
| O gasto passou de 100% | O orçamento só avisa ou, se impede, não desliga o que já estava ligado |
| O total do time no painel é diferente do gasto do orçamento | O período ou o fuso é outro. O painel usa o fuso do navegador; o orçamento, o do preço |
| O gasto do primeiro mês parece baixo | Só conta o que foi medido desde a [instalação do painel de uso](uso.md#quando-os-números-surpreendem) |
| "O custo real é maior" ou "O gasto real é maior" | De parte do tempo não se sabe quanto foi reservado, e ela conta como zero |
| O time recebeu o mesmo aviso duas vezes no mês | O preço, a moeda ou o valor do orçamento mudou, ou o time passou a impedir novas sandboxes |
| O custo de uma sandbox é "nos últimos 400 dias" | O uso mais antigo que isso é apagado, ou antes, se a organização [guarda por menos tempo](auditoria.md#por-quanto-tempo-guardar) |

O porquê do desenho está nos ADRs [0028](../adr/0028-custo-do-recurso-reservado.md) e [0033](../adr/0033-quota-e-bloqueio-por-time.md).
