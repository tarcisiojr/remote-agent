# 0030 — Uma versão de blueprint é testada numa sandbox, com a conta de uma pessoa

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

Uma versão de blueprint passava a valer assim que a imagem ficava pronta. Se a preparação quebrasse, quem descobria era a próxima pessoa a abrir uma sandbox. E nada refazia as imagens: as correções de segurança só chegavam quando alguém salvava de novo.

Atualizar sozinho sem testar trocaria um problema por outro. O teste vem primeiro, e a atualização automática se apoia nele.

## Decisão

- **O teste é uma sandbox de verdade, descartável.** Ela abre com a versão nova, clona um repositório, roda a preparação e os comandos de `checks`. Só um teste que passa faz a versão valer; em qualquer outro fim, a anterior continua.
- **O estado da versão no banco diz em que ponto a rodada está.** A versão em teste fica `testing`, e a que falha, `rejected`. Nenhum caminho a leva a valer sem passar pelo teste: nem a verificação da imagem, nem uma exceção de segurança registrada no meio. Um reinício do control plane continua a rodada de onde parou.
- **A sandbox usa a conta de código e uma vaga de uma pessoa, que escolheu isso.** Uma edição usa a conta de quem salvou. O repositório é lido com a conta de quem o configurou, a **responsável**. Ninguém escolhe a conta de outra pessoa; quem edita pode assumir com a própria.
- **Essa conta só lê, e só aquele repositório.** O `push` é recusado no control plane. A sandbox não recebe as variáveis de ambiente, o login dos agentes nem os perfis da pessoa, e ninguém entra nela.
- **O teste cede a vaga.** Ele conta à parte nos limites e no uso, como uma reserva, e espera ou sai quando a pessoa precisa da vaga.
- **A saída só aparece para quem edita o blueprint,** depois de limpa. Avisos, webhooks e auditoria levam o comando e o código, nunca a saída.
- **Vem desligado, por blueprint.** Ligar gasta uma vaga e uns minutos de alguém a cada versão.

## Alternativas consideradas

- **Rodar os comandos no fim do build:** não prova o clone, a preparação, a rede nem o usuário sem privilégio, que é onde as versões quebram.
- **Uma conta da plataforma para ler os repositórios:** seria uma credencial que alcança tudo, e o blueprint de um viraria caminho para o código de outro.
- **Usar a conta de quem criou o blueprint sem perguntar:** a pessoa não saberia que emprestou, e o catálogo não tem dono.
- **Entregar as variáveis de ambiente ao teste:** qualquer pessoa que edita o blueprint escreveria um comando que as lê.
- **Tentar de novo sozinho quando um comando falha:** esconderia o teste que falha às vezes. Só a queda da própria sandbox é repetida, uma vez.
- **Publicar e voltar atrás se falhar:** quem abrisse uma sandbox no meio receberia a versão quebrada.

## Consequências

- Salvar demora mais para valer num blueprint com teste, e a edição seguinte espera o resultado ou o cancela.
- O teste pode passar e a sandbox de alguém falhar, por uma variável, um login ou um tamanho que ele não tem. A tela diz o que ele não cobre.
- Quem não tem folga entre as sandboxes ligadas espera; depois de 24 horas sem vaga, o teste falha com esse motivo.
- A imagem da sandbox precisa trazer um `agentd` que conheça o teste. Num blueprint com Dockerfile de uma base antiga, ele falha e diz isso; construir de novo resolve.
