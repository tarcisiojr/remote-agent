# 0056 — A versão aproveita o CI que já aprovou o mesmo commit

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

Uma tag só sai de um commit da `main` que já passou no CI completo. O workflow de versão repetia tudo: mais 16 minutos e outra chance para um teste que varia. Na 0.5.0 um deles falhou, o commit era o mesmo que o CI tinha aprovado meia hora antes, e a tag ficou sem imagens.

Repetir o mesmo teste no mesmo código não prova nada novo sobre a versão. O que é da versão são as imagens: a construção, a varredura e o ensaio da publicação.

## Decisão

- **A versão procura uma execução do CI que aprovou exatamente aquele commit** (`scripts/release/approval.py`). Se houver, os testes não se repetem, e o resumo diz de qual execução a aprovação veio.
- **Conta só a execução** do arquivo `ci.yml`, e não de um workflow com o mesmo nome; iniciada por um `push` neste repositório; com o mesmo sha; e com **todos** os jobs de um CI completo terminados com sucesso, nenhum a mais, a menos ou pulado. Um CI que pulou o cluster porque "nada mudou" não serve.
- **Vale também a de um branch `ci/`.** É onde o commit é testado antes de ir para a `main`, e a da `main` costuma ainda estar rodando quando a tag chega. O workflow que rodou é o do próprio commit, que o `release.py` exige estar na `main`. Quem pode enviar um branch `ci/` já pode escrever no repositório.
- **Na dúvida, os testes rodam.** Sem aprovação, com a API fora do ar ou com uma resposta estranha, a versão faz tudo como antes. Nenhuma falha da conferência aprova nem impede.
- **O resto nunca é dispensado:** o commit na `main`, a tag, o chart e o changelog, a varredura das imagens e das dependências, a construção com TLS conferido, o ensaio da publicação e as assinaturas. A varredura das dependências saiu dos testes e roda sempre, porque a base de falhas muda todo dia e o CI a pula, quando nada mudou, sem deixar marca na API.
- **Permissão mínima:** só o job da conferência ganha `actions: read`. Da resposta da API sai apenas o número da execução, conferido como número. Nenhum outro texto dela vai a um comando, à saída ou ao resumo.

## Alternativas consideradas

- **Repetir só o teste que falhou:** esconderia o defeito, do teste ou do produto, também no CI das mudanças.
- **Aproveitar parte de uma execução** (repetir só o cluster, por exemplo): mais casos para errar, por um ganho raro. O commit de uma versão muda o `Chart.yaml`, e por isso o CI dele já inclui o cluster.
- **Aceitar a execução de um pull request:** ela testa a junção com a `main`, que é outro commit, e pode vir de um fork.
- **Um status ou uma etiqueta no commit dizendo "aprovado":** quem escreve no repositório poderia criá-lo à mão.
- **Uma ação de terceiro que faz isso:** daria a um código de fora a decisão de pular os testes de uma versão.

## Consequências

- A lista de jobs está em `approval.py`, e um teste a compara com os workflows: um job que entra, sai ou muda de nome reprova o CI até ser atualizada.
- Com um job pulado, o GitHub pularia todos os seguintes. Por isso cada job da versão diz a condição por extenso, e um teste percorre as combinações: aprovado, sem aprovação, falha e cancelamento em cada etapa.
- O ensaio da atualização parte da última versão publicada. Numa execução aproveitada, é a que era a última quando o CI rodou.
- Os testes que variam precisam ser achados antes, e não na hora de publicar: [testes instáveis](../development/testes-instaveis.md).
