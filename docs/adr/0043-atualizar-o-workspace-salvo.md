# 0043 — O workspace de um blueprint salvo é atualizado numa cópia, que só vale depois do teste

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

Um blueprint salvo de uma sandbox guarda o workspace: o repositório clonado, as dependências instaladas, os arquivos gerados. Ele envelhece a cada commit do projeto, e a única saída era abrir uma sandbox, atualizar e salvar outra vez.

O [ADR 0030](0030-manutencao-dos-blueprints.md) já testa cada versão e refaz a imagem. Faltava o workspace, que é diferente em dois pontos: ele tem coisas que só existem ali, e é copiado por quem está criando uma sandbox naquele instante.

## Decisão

- **É o mesmo motor.** A atualização é uma versão nova, com os mesmos arquivos, a mesma conta emprestada, a mesma vaga, o mesmo prazo e os mesmos motivos para parar. Ela ganha uma etapa: depois do teste, a rodada entra em **salvando**.
- **Cada atualização salva em outro volume.** O que passa a valer é gravado junto com a versão, numa transação só. Até ela, nada muda; quem cria uma sandbox no meio copia o antigo inteiro ou o novo inteiro.
- **A sandbox de teste é parada antes da cópia,** para nada escrever no meio. A cópia passa pela mesma verificação de credenciais de quem salva pela tela, que agora também olha a configuração do git.
- **Depois da cópia, a conta e as regras são conferidas de novo.** Ela pode demorar, e nesse tempo a pessoa pode ter saído do time ou o repositório ter saído da lista permitida.
- **Nada que só existe no workspace é descartado em silêncio.**

  | O que o workspace tinha | O que acontece |
  |---|---|
  | Arquivo novo, ignorado ou mudado | Fica, e a saída da rodada o lista, menos os ignorados |
  | Os mesmos arquivos mudados no remoto | A rodada falha e diz quais. Nada é mesclado |
  | Commit que nunca foi enviado | A rodada falha e diz quais |
  | Outro branch | Passa para o branch da manutenção, e a saída diz |
  | Repositório diferente do da manutenção | A rodada falha |

- **Só vale o último workspace.** As versões guardam os arquivos do blueprint, e não uma cópia do disco cada uma. Restaurar os arquivos originais mantém o workspace atual.
- **O que sai espera uma hora.** O volume trocado, e o de uma cópia que não valeu, ficam anotados no banco antes de existir. Um reinício no meio não os perde, e só se apaga o que está anotado, nunca o que se acha pelo nome.
- **É uma escolha à parte.** Num blueprint com Dockerfile, refazer a imagem e atualizar o workspace são opções separadas. A correção de uma falha de segurança refaz só a imagem.
- **O disco aparece antes.** A tela mostra o tamanho do workspace e diz se a cópia divide o disco com o original. No Docker, a cópia é recusada se deixaria menos de 1 GB livre.

## Alternativas consideradas

- **Atualizar o volume no lugar:** gasta menos disco, mas quem cria uma sandbox no meio recebe um workspace pela metade, e uma falha estraga o que valia.
- **Clonar do zero a cada vez:** simples, mas perde os arquivos que só o workspace tem, e que costumam ser a razão de salvá-lo.
- **Fazer merge ou rebase do que é local:** o resultado seria um código que ninguém leu, entregue a todos que usam o blueprint.
- **Descartar o que conflita e avisar:** o aviso chegaria depois da perda.
- **Guardar um workspace por versão, para voltar:** multiplica o disco por até 20. Quem quer um ponto fixo duplica o blueprint.
- **Apagar o antigo assim que o novo vale:** quem estava copiando perderia a origem no meio.

## Consequências

- Sem cópia instantânea, cada atualização precisa do dobro do espaço por cerca de uma hora.
- Uma preparação que muda um arquivo do git, como um lockfile, deixa a mudança no workspace. Quando o remoto mudar o mesmo arquivo, a rodada falha. O guia recomenda comandos que não o mudam, como `npm ci`.
- Um workspace atualizado depois de um backup não volta com ele: o banco restaurado aponta para o volume anterior, que já foi apagado. Salve o blueprint de novo. A restauração desliga a opção.
- A verificação de credenciais reconhece formatos conhecidos. Um segredo escrito pela preparação noutro arquivo vai para o blueprint, como quando se salva pela tela.
