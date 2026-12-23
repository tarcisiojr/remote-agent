# Painel de uso

**Configurações → Uso** mostra quanto a plataforma é usada num período: pessoas ativas, sessões, tarefas, tempo das sandboxes ligadas e recursos reservados. Não há o que configurar: a medição começa quando esta versão é instalada, e a tela diz desde quando há dados.

## Quem vê o quê

| | O próprio uso | O total de um time | A organização e a linha de cada time |
|---|---|---|---|
| Qualquer pessoa | sim | não | não |
| Maintainer | sim | só o dos times que mantém | não |
| `auditor` e `admin` | sim | todos | sim |

Ninguém vê o uso de outra pessoa, nem o administrador: a tela, a API e o CSV só trazem totais, sem nome de pessoa, sandbox, sessão ou repositório.

**Isso não é anonimato.** Num time em que só uma pessoa trabalha, o total do time é o uso dela. A tela não mostra os dias de um time, mas eles não são segredo para quem o vê: a API aceita períodos curtos e qualquer fuso, e consultar um período por vez monta a série diária e até a de cada hora. Num time pequeno, isso equivale a ver quando a pessoa trabalhou.

## O que cada número quer dizer

| Número | Como é contado |
|---|---|
| Pessoas ativas | Quem teve uma sandbox própria ligada no período, ou abriu uma sessão. Tarefas e reservas não contam. Quem usou em dois times conta em cada um, e uma vez só na organização |
| Sessões | As abertas no período, pelo agente e pelo modo: acompanhada por alguém ou autônoma. As que voltam sozinhas ao retomar a sandbox não contam de novo |
| Tarefas | As criadas no período, pelo estado que têm agora. As que [saíram da fila](tarefas-em-espera.md) sem começar contam à parte das que falharam. Recomeçar uma tarefa não cria outra |
| Tempo ligada | A soma do tempo de cada sandbox: duas ligadas por 1 hora são 2 horas. Criar, retomar e suspender não contam |
| Processador (vCPU·h) e memória (GB·h) | O tempo ligada vezes o que a sandbox **reservou**, não o que consumiu. Uma sandbox de 2 vCPU e 4 GB ligada por 2 horas são 4 vCPU·h e 8 GB·h, mesmo parada |
| Custo estimado | Só com um [preço definido](orcamento.md): o que foi reservado vezes o preço atual. Não inclui o uso do modelo, disco nem rede |
| Pessoas, tarefas e reservas | De onde vem o tempo: sandboxes que alguém abriu, as de tarefas autônomas e as que a plataforma deixa prontas para a próxima tarefa |

O uso fica com o time em que a sandbox estava **na hora**. Mudar a sandbox de time, tirar alguém dele ou apagar algo não muda o que já foi contado: o de um time apagado passa para a linha **Times apagados**. O que não é de time nenhum aparece em **Pessoal, sem time**.

## Período e fuso

Escolha 7, 30 ou 90 dias, ou o mês passado. Os dias começam à meia-noite do fuso do seu navegador, que a tela mostra. A API aceita qualquer período de até 92 dias, em qualquer fuso.

No gráfico por dia, as setas do teclado, o ponteiro ou o toque escolhem um dia, e **Ver em tabela** mostra os mesmos números. No celular, 90 dias viram semanas.

## Exportar

**Exportar CSV** baixa o que está na tela, com uma linha por time. Baixar o uso de um time ou da organização fica na auditoria (`usage.export`), com quem baixou, o alcance e o período.

O arquivo usa vírgula entre as colunas, ponto nos decimais e aspas em todos os campos. Um nome de time que começa com `=`, `+`, `-` ou `@` ganha um apóstrofo na frente, para a planilha não o tomar por fórmula.

Para levar os números a outra ferramenta, use a API com um [token](../development/api-tokens.md) de escopo `usage:read`:

```bash
curl -H "Authorization: Bearer $TOKEN" \
  "https://agentes.example.com/api/v1/usage?scope=organization&from=2026-03-01&to=2026-03-31&timeZone=America/Sao_Paulo"
```

Com um preço definido, o arquivo termina com as colunas `custo` e `moeda`.

## Quando os números surpreendem

| O que aparece | Por quê |
|---|---|
| "Medindo desde…" | O período começa antes da instalação desta versão. Nada é estimado para trás |
| "vCPU·h e GB·h estão incompletos" | De alguma sandbox não se sabe quanto reservou, em geral porque o blueprint dela foi apagado. O tempo ligada está certo |
| A plataforma esteve fora do ar | A sandbox que continuou ligada conta inteira. A que parou junto conta até o último minuto em que a plataforma estava no ar |
| A plataforma reiniciou duas vezes seguidas | Se a segunda partida vem antes de a primeira confirmar quem parou, o que ocorre em cerca de um minuto com o Docker ou o Kubernetes respondendo, a que parou na primeira queda conta até a segunda |
| Um container sumiu ou parou com a plataforma no ar | A sandbox conta até a plataforma perceber: `CP_LOST_AFTER` (2 minutos de fábrica) e mais uma ou duas conferências, uma a cada quarto desse prazo |
| O servidor inteiro reiniciou | Se o Docker religa os containers, a plataforma os encontra ligados e o tempo em que o servidor ficou desligado conta |
| Todas as sandboxes sumiram de uma vez, com os volumes | Elas seguem contando: a plataforma supõe que está ligada a outro Docker ou cluster e não dá nenhuma como perdida |
| Depois de restaurar um [backup](backup.md) | O uso volta como estava na cópia. O tempo entre ela e a restauração não conta |

O uso fica guardado por 400 dias, para comparar um mês com o mesmo mês do ano anterior; depois é apagado sozinho. O administrador muda esse prazo em [Retenção de dados](auditoria.md#por-quanto-tempo-guardar). A rotina `retention` cuida disso e aparece nas [métricas](observabilidade.md#o-que-cada-uma-diz).

O porquê do desenho está no [ADR 0024](../adr/0024-medir-o-uso.md).
