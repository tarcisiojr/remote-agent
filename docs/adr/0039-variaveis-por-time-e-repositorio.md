# 0039 — Variáveis por time e por repositório, buscadas a cada partida

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

As variáveis de ambiente eram só da pessoa e iam a todas as sandboxes dela. Um token de staging do time precisava ser copiado para cada membro, e um segredo de um projeto chegava aos agentes de todos os outros.

Elas entravam no ambiente do container, que é fixado na criação. Retomar uma sandbox suspensa usa o mesmo ambiente: um segredo de time posto ali voltaria mesmo depois de o dono sair do time.

## Decisão

Há quatro escopos. Quando o nome se repete, vale o primeiro desta lista:

1. da pessoa, num repositório;
2. da pessoa, em todos;
3. do time, num repositório;
4. do time, em todos.

| Pessoa no repositório | Pessoa | Time no repositório | Time | A sandbox do time recebe |
|---|---|---|---|---|
| — | — | — | `d` | `d` |
| — | — | `c` | `d` | `c` |
| — | `b` | `c` | `d` | `b` |
| `a` | `b` | `c` | `d` | `a` |
| `a` | — | — | `d` | `a` |
| Só em outro repositório | — | — | `d` | `d` |

| Sandbox | Recebe as do time? |
|---|---|
| Do time, de um membro ativo | Sim |
| Pessoal de um membro, ou de outro time | Não |
| Do time, cujo dono saiu, foi desativado ou virou auditor | Não, nas sessões novas |
| Do time, com a regra desligada pela organização ou pelo time | Não, nas sessões novas |
| De reserva | Só quando uma tarefa a pega |
| Do revisor de código ou de teste de blueprint | Nunca |
| Criada antes desta versão | Não: ela só recebe as da pessoa que valem em todos os repositórios |

- **A da pessoa sempre vence.** Quem cuida do time não troca o que alguém definiu para si, e a tela diz a ela por que a do time não foi usada.
- **O repositório é o da criação da sandbox**, comparado por inteiro: servidor, porta e caminho, sem diferenciar maiúsculas. Um grupo não vale, e o que o agente clonar depois não conta.
- **A sandbox busca as variáveis** ao partir, ao reconectar, quando a plataforma avisa que algo mudou e **antes de abrir cada sessão**, também a de uma tarefa. O aviso sai uma vez só e pode se perder: quem garante que a sessão nova não abre com um segredo revogado é a última busca. As de time e as de repositório nunca entram no ambiente do container. O control plane as resolve de novo a cada busca, num lugar só (`controlplane/variables.go`).
- **Sem resposta em 3 segundos, a sessão abre sem as do time.** Não dá para saber se ainda valem, e o terminal da pessoa não pode ficar preso. As da pessoa ficam, o terminal avisa, e as do time voltam para as sessões seguintes quando a plataforma responder. A sessão só não abre se nem tirá-las for possível, como num disco cheio.
- **Uma sessão nova abre com o que vale naquele momento.** O que um processo aberto já leu fica com ele: nenhum sistema recolhe isso.
- **O valor não volta.** Fica no cofre, num caminho por variável, com o titular, o nome e o repositório conferidos na leitura. O banco guarda só o resto, e se o cofre confirmou o valor. Gravar põe a linha, depois o valor, depois a confirmação, e só então muda quem a salvou. Apagar tira a confirmação, depois o valor, depois a linha. Uma queda no meio deixa uma variável marcada como sem valor, que a tela mostra e nenhuma sandbox recebe, e nunca um segredo esquecido no cofre. Apagar o time segue a mesma ordem, avisa as sandboxes mesmo se parar no meio, e pode ser repetido.
- **Maintainers e a administração guardam, trocam e apagam as do time;** os membros veem os nomes. Não há acesso por token de API nem pelo agente: `request_secret` só pede, e o que a pessoa salva é dela.
- **Nomes de time são mais restritos.** Além dos reservados pela plataforma, são recusados os que mudam como um programa roda ou para onde ele fala, como `NODE_OPTIONS`, `GIT_*` e `LD_*`. Num time, eles mandariam na sandbox de cada membro, com o login dele. A recusa é por família de programa (`CARGO_*`, `YARN_*`, `AWS_*`), com exceção para as credenciais conhecidas dela, como `CARGO_REGISTRY_TOKEN`. **A lista reduz o risco e não é completa:** qualquer programa pode ler um nome que ela não conhece. Quem cuida das variáveis de um time já é alguém em quem os membros confiam.
- **Um time não troca o login do agente.** Cada adaptador declara os nomes que tomam o lugar do login da pessoa, e eles são recusados no time: cada membro passaria a usar, e a gastar, a conta de outro sem ter escolhido.
- **Os textos são conferidos contra o que parece segredo.** Notas, perfis, propostas e repasses com o valor de uma variável são recusados. Das de time, só contam as que parecem segredo, pelo nome ou pelo valor: um `NODE_ENV=production` barraria os textos de todos os membros. Uma senha feita de palavras, num nome que não diz que é senha, escapa.
- **Remover devolve a da imagem.** Se a imagem definia o mesmo nome, como `JAVA_HOME`, o valor dela volta. Não vale para as da pessoa em todos os repositórios, que já nascem no ambiente do container por cima do da imagem.
- **A regra `sandbox.teamVariables`** nasce ligada. A organização desliga, e o time só pode recusar. Desligada, nada é entregue nem guardado, e apagar continua possível.
- **Limites:** 100 da pessoa em todos os repositórios, 50 da pessoa somando os repositórios e 50 por time, com 8 KB por valor.

## Alternativas consideradas

- **A do time vence a da pessoa:** serviria para impor um valor, mas trocaria em silêncio a credencial de alguém. Impor é papel das regras, não de uma variável.
- **Recusar nomes repetidos entre os escopos:** quem cuida do time descobriria os nomes das variáveis de cada pessoa.
- **Pôr as do time no ambiente do container e recriá-lo quando mudam:** derruba o trabalho aberto, e a sandbox suspensa ainda voltaria com o valor antigo.
- **Entregar por um arquivo que o agente lê quando quer:** cada agente precisaria saber dele.
- **Casar por grupo ou prefixo de repositório:** um repositório novo no grupo receberia segredos sem ninguém decidir.

## Consequências

- Quem tem uma credencial em duas variáveis, como usuário e senha, e define só uma delas para si mistura a sua com a do time. A tela mostra a origem de cada uma.
- Se a plataforma não responde quando a sandbox parte, ela abre depois de 10 segundos sem as de time e de repositório, e as recebe quando a busca der certo. As sessões abertas nesse intervalo ficam sem elas.
- Quem sai do time pode ter copiado o valor. Só trocá-lo no serviço de origem resolve, e a tela diz isso.
- O backup não leva os valores de time e de repositório, e a restauração apaga as linhas: um segredo apagado depois da cópia não volta. Alguém os guarda de novo.
