# 0028 — Custo é o recurso reservado vezes um preço da organização

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

O [painel de uso](../operations/uso.md) diz quantas vCPU·h e GB·h cada time reservou, mas não quanto isso representa nem quando é demais. Quem administra quer dar a cada time uma verba e saber antes de ela acabar.

O custo que mais chama a atenção, o do modelo, a plataforma não conhece: cada pessoa entra com o próprio login, e essa credencial não é lida.

## Decisão

- **Custo = vCPU·h reservadas × preço + GB·h reservados × preço.** Os trechos do [ADR 0024](0024-medir-o-uso.md) já trazem as duas quantidades. As telas dizem "custo estimado" e o que ficou de fora: modelo, disco e rede.
- **Um preço só, da organização,** com a moeda em texto livre. Sem preço, não há custo em lugar nenhum, e nada muda para quem não configurar.
- **O preço atual vale para todo o período mostrado.** O CSV baixado guarda o de um mês fechado.
- **Valores inteiros, em milionésimos da moeda,** com teto de um bilhão. A conta é feita num lugar só, no servidor, com um arredondamento no fim.
- **O orçamento é a verba do mês de um time e só avisa,** em 80% e em 100%, uma vez por mês cada. Nada é recusado, desligado nem apagado.
- **O mês é o do calendário, no fuso definido junto com o preço.** Com o fuso de quem olha, cada pessoa veria um total.
- **Só a administração muda o preço e a verba,** e nenhum token de API o faz.
- **O gasto nunca é guardado:** é somado dos trechos a cada consulta. Não há saldo para divergir.
- **A marca de "já avisei" é uma atualização condicional na linha do orçamento.** Só quem a muda avisa, o que serve para mais de um control plane. Se o processo cair entre marcar e enviar, o aviso se perde, e a tela continua mostrando o estado; o contrário repetiria mensagens. O que o aviso precisa é lido antes de marcar, para uma falha do banco não gastá-lo.
- **Mudar a verba, o preço ou a moeda apaga essa marca,** a do preço em todos os times. Um preço digitado errado avisa à toa, e não pode calar o resto do mês; em troca, o aviso certo pode se repetir. A marca só vale se o preço e a verba ainda são os da soma.
- **O custo de uma sandbox é só do dono dela.** O maintainer e a administração veem o time em total.

## Medição

Um milhão de trechos em 400 dias, no Postgres 17 num container local, o melhor de três:

| O que | Tempo |
|---|---|
| Gasto de um mês, por time | 0,03 s |
| Custo de uma sandbox | 0,001 s |
| Criar o índice por sandbox, ao atualizar | 0,5 s |

Para repetir, o mesmo comando do ADR 0024.

## Alternativas consideradas

- **Contar tokens do modelo:** exigiria ler a credencial ou o tráfego de cada pessoa, e cada agente conta de um jeito.
- **Ratear o custo entre as sessões:** as sessões de uma sandbox dividem os mesmos recursos, e não se guarda quando cada uma termina. O número seria inventado.
- **Guardar cada preço com a data em que passou a valer:** uma tabela e uma conta por trecho a mais, para um valor que já é estimativa.
- **Preço por tamanho, por time ou por nó:** fica para quando alguém precisar.
- **Desligar sandboxes ao atingir o orçamento:** interromper um agente custa mais do que as horas que economiza, e a suspensão por falta de uso já recolhe o que está parado.
- **Orçamento entre as regras do time** (`TeamPolicy`): elas são herdadas e só apertadas pelo time. Uma verba não é herdada.
- **Orçamento por pessoa:** diria a alguém quem gastou, o que o ADR 0024 recusa.

## Consequências

- Mudar o preço muda o custo de meses passados.
- O trabalho sem time não entra em nenhum orçamento; aparece em total, na linha "Pessoal".
- O gasto pode passar da verba. Impedir novas sandboxes, e limitar quantas um time tem ligadas, são opções decididas no [ADR 0033](0033-quota-e-bloqueio-por-time.md).
