# 0030 — Versões de blueprint são testadas, e refeitas, com a conta de uma pessoa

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
- **A saída só aparece para quem edita o blueprint,** depois de limpa e sem as credenciais de formato conhecido. Quem responde é código de quem edita o blueprint, então só se aceita um comando que está em `checks` e um commit que parece um. Avisos, webhooks e auditoria levam o comando e o código, nunca a saída.
- **Vem desligado, por blueprint.** Ligar gasta uma vaga e uns minutos de alguém a cada versão.

### Refazer a imagem sozinho

- **A atualização é uma versão nova com os arquivos que já valem.** Ela é construída sem cache, verificada e testada como uma edição. Sem o teste ligado, não há atualização automática. Só vale para blueprints com Dockerfile: numa imagem pronta, não há o que refazer.
- **Quando:** na data escolhida, no máximo uma vez por dia. Com a opção ligada, também quando surge a correção de uma falha da própria imagem que as regras impedem (ou crítica, se elas só avisam), no máximo uma vez por semana.
- **Uma por vez na instalação,** para as construções não disputarem a máquina; a que já construiu e espera uma vaga não segura as outras. **Uma edição passa na frente:** ela cancela a atualização em curso, e enquanto há uma versão de alguém sem valer, nada é refeito por cima dela.
- **A conta é de quem ligou, e o sim vale para os arquivos daquele momento.** Se outra pessoa os muda, as atualizações param até a responsável confirmar: código novo de outra pessoa não roda com a conta dela sem ela saber. Ninguém liga a atualização com a conta de outra pessoa.
- **O sim diz o que foi lido.** Ligar, assumir e retomar levam o resumo dos arquivos em vigor que a tela mostrou. Se eles mudaram depois, o pedido é recusado, qualquer que seja o motivo da pausa.
- **A rodada guarda o repositório, a branch e a conta com que nasceu,** e só lê isso: mudar a manutenção depois não aponta a conta de alguém para outro lugar. Quem salva ou pede um teste e não escolheu o repositório vê qual é, e o pedido leva o que a pessoa viu.
- **Deixar de emprestar vale na hora.** Desligar, assumir ou trocar o repositório ou a conta cancela a atualização em curso, e cada passo confere de novo que a pessoa ainda empresta.
- **Ela também para** se a responsável sai ou deixa de poder editar o blueprint, se a conta de código é removida e depois de três falhas seguidas. Quem pode agir recebe um aviso; quando dá certo, ninguém recebe.

## Alternativas consideradas

- **Rodar os comandos no fim do build:** não prova o clone, a preparação, a rede nem o usuário sem privilégio, que é onde as versões quebram.
- **Uma conta da plataforma para ler os repositórios:** seria uma credencial que alcança tudo, e o blueprint de um viraria caminho para o código de outro.
- **Usar a conta de quem criou o blueprint sem perguntar:** a pessoa não saberia que emprestou, e o catálogo não tem dono.
- **Entregar as variáveis de ambiente ao teste:** qualquer pessoa que edita o blueprint escreveria um comando que as lê.
- **Tentar de novo sozinho quando um comando falha:** esconderia o teste que falha às vezes. Só a queda da própria sandbox é repetida, uma vez.
- **Publicar e voltar atrás se falhar:** quem abrisse uma sandbox no meio receberia a versão quebrada.
- **Aceitar de uma vez tudo o que outros editarem:** simples, mas quem pode editar o blueprint passaria a escrever comandos que rodam com a conta de outra pessoa, de madrugada.
- **Refazer todas as imagens na mesma noite:** uma instalação com um só construtor passaria a manhã na fila, atrás de quem quer salvar uma edição.
- **Mudar as versões fixadas no Dockerfile:** é uma decisão de quem o escreveu. A plataforma avisa quando a falha continua por causa delas.

## Consequências

- Salvar demora mais para valer num blueprint com teste, e a edição seguinte espera o resultado ou o cancela.
- O teste pode passar e a sandbox de alguém falhar, por uma variável, um login ou um tamanho que ele não tem. A tela diz o que ele não cobre.
- Uma equipe em que várias pessoas editam o mesmo blueprint precisa que a responsável confirme depois das edições dos outros. É o preço de não rodar código novo com a conta de quem não sabe dele.
- Uma atualização pode trazer um pacote novo que quebra algo que os `checks` não cobrem. As versões anteriores ficam no histórico para voltar.
- Quem não tem folga entre as sandboxes ligadas espera o tempo que for, porque a falta de vaga não é uma falha da versão. As pessoas são avisadas uma vez, depois de 24 horas.
- A imagem da sandbox precisa trazer um `agentd` que conheça o teste. Num blueprint com Dockerfile de uma base antiga, ele falha e diz isso; construir de novo resolve.
