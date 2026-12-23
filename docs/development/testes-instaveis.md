# Testes instáveis

Um teste que ora passa, ora falha, derruba a mudança de quem não tem nada com isso e ensina a ignorar o CI. Ele pode estar certo: às vezes é o produto que tem uma corrida. Por isso nada aqui repete um teste até ele passar.

## Achar

O workflow **Testes instáveis** roda toda madrugada, fora do caminho das mudanças, e pode ser disparado à mão. Ele repete os testes em ordem sorteada, com só dois processadores, e o resumo da execução diz quais variaram, com o erro e o comando para repetir na mesma ordem.

| Parte | O que repete |
|---|---|
| Go | tudo, com `-race` e a cobertura do CI, 6 rodadas |
| Web | tudo, com a cobertura, 8 rodadas |
| E2E | os cenários do grupo `geral`, 4 rodadas, cada uma numa plataforma nova |

Na sua máquina:

```bash
make flaky                                             # Go, 5 rodadas
make flaky ROUNDS=20 ARGS="-- ./internal/relay"        # um pacote
make flaky SUITE=web ROUNDS=10 ARGS="-- src/features/terminal"
make flaky SUITE=e2e ROUNDS=3 ARGS="-- -g anexa"
```

`ARGS="--cpus 2"` tira processadores da rodada, só no Linux. No Mac, a carga vem do que mais estiver rodando.

**Varia** quer dizer que o teste passou em alguma rodada. **Falha sempre** pode ser um defeito comum, ou um teste que depende da ordem do arquivo.

## Corrigir

Antes de mexer no teste, responda se o produto pode fazer aquilo com uma pessoa. Se pode, o defeito é dele.

| O que varia | O que fazer |
|---|---|
| Cobra que algo termine depressa | Cobre a ordem do que acontece. Sem rede de verdade, `testing/synctest`. Se só o tempo distingue, faça o código errado demorar muito mais do que o limite |
| Espera um resultado por pouco tempo | Espere 15 s ou mais: quem passa não demora mais por isso |
| O aviso vai por um canal que ninguém ouve ainda | Uma vaga no canal: `make(chan struct{}, 1)` |
| Depende da ordem de um mapa ou da consulta | Ordene no produto, se a pessoa vê a ordem; senão, compare sem ordem |
| Só passa depois, ou antes, de outro teste | Desfaça o que o teste troca: `t.Setenv`, `t.Cleanup`, `vi.restoreAllMocks()` |
| No e2e, digita antes de ver o prompt | `terminal.type`, ou espere o texto aparecer antes do próximo passo |

**Prove que o teste mudado ainda reprova o código errado:** estrague o código de propósito e veja a falha.

## O que o CI recusa

`internal/testrules` lê os testes do Go e reprova dois padrões que já nos pegaram: o aviso enviado sem espera a um canal sem vaga, e um limite de tempo real menor que 5 s fora do `synctest`. Só entra ali o que dá para reconhecer sem falso alarme. A ordem de um mapa, por exemplo, só a repetição acha.
