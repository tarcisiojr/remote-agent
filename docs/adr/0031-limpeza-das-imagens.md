# 0031 — Limpeza das imagens: relatar antes de apagar, e parar o registry para recuperar o disco

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

Cada versão de blueprint e cada instalação de agente é uma imagem de alguns GB. A anterior é apagada quando a nova fica pronta, menos se uma sandbox ainda a usa; quando essa sandbox é apagada, a imagem fica para sempre. No registry do cluster ([ADR 0009](0009-registry-do-cluster-para-blueprints.md)), mesmo a apagada continua ocupando o disco até a coleta de lixo, que ninguém rodava.

Errar aqui custa caro: sem a imagem, uma sandbox suspensa não retoma. E o registry apaga pelo conteúdo, não pelo nome: duas versões idênticas são a mesma imagem.

## Decisão

- **Desligada por padrão; relatar vem antes de apagar.** O modo de apagar só é aceito depois de um relatório, e cada imagem espera 7 dias seguidos na lista. Sair dela, ou o nome passar a ter outro conteúdo, recomeça a contagem. O prazo é fixo: o que se ajusta é apagar ou não.
- **Uma regra só para "em uso", por nome e por digest,** para a limpeza, para a troca de versão e para a de agente. Seguram a imagem: a versão em vigor ou por decidir, o agente cadastrado, toda sandbox (ligada, suspensa ou reserva) e o que o Docker ou o cluster dizem que está em uso. O banco é lido de novo logo antes de cada exclusão, com os digests já resolvidos, e uma leitura que falha não apaga nada.
- **Quem passa a usar uma imagem confere depois de gravar.** Copiar um blueprint demora, e a imagem pode ser trocada no meio. O conteúdo que está saindo fica marcado antes da última leitura do banco: quem gravou depois dela vê a marca, ou que a imagem já não existe, e desfaz. A marca fica na memória, e basta porque há um control plane só; com mais de um, ela precisa ir para o banco.
- **Só entra na lista o que a plataforma reconhece como seu:** blueprints e agentes cadastrados, da própria instância no Docker. O resto do registry nunca é listado.
- **A coleta de lixo roda no initContainer do próprio registry,** com ele a zero réplicas. A permissão nova é só `get` e `patch` em `deployments/scale` do Deployment `registry`, e só com `registry.compact.enabled`. Um cadeado (`flock`) no volume impede a coleta com outro registry no ar, sem precisar dar ao control plane a leitura dos pods.
- **Sem `--delete-untagged`.** Provado com o registry 2.8.3: a coleta simples preserva as imagens que só se usam pelo digest; com a opção, elas somem, e os índices de várias arquiteturas quebram.
- **A parada é gravada no banco antes de acontecer.** Se o control plane cai, religar o registry é a primeira coisa que ele faz ao voltar.
- **O fim é conferido, não suposto.** A coleta pode falhar e o registry sobe do mesmo jeito. A plataforma guarda uma camada que nenhuma outra imagem tinha e pergunta por ela depois. Sem essa camada, ou sem resposta, o resultado é "não conferida", nunca "concluída".
- **Duas paradas sem o disco voltar, e ela não tenta mais sozinha.** O registry não sai do ar todo dia à toa; a pedido, continua valendo.

## Alternativas consideradas

- **Apagar direto, sem relatório:** mais simples, mas a primeira execução numa instalação antiga apagaria dezenas de imagens sem ninguém ter visto a lista.
- **Um CronJob com a coleta:** precisaria montar o volume junto com o registry ou de permissão para pará-lo, e não saberia dos builds em curso.
- **Registry em modo somente leitura durante a coleta:** exige reiniciá-lo duas vezes e trocar a configuração; os builds parariam do mesmo jeito.
- **Dizer quantos GB voltaram:** medir o volume pediria acesso a ele. A tela mostra a estimativa, pelas camadas que nenhuma outra imagem usa.

## Consequências

- A parada do registry é provada num cluster kind a cada mudança do chart (`make kube-upgrade-check`): a permissão, o cadeado entre dois pods, o disco de volta e o `helm upgrade` com ele parado.
- Muda a consequência do ADR 0009: o espaço do registry passa a voltar sozinho, para quem liga a opção.
- O registry do cluster fica fora do ar por alguns minutos quando recupera o disco. Quem não aceita isso usa um registry externo, com a retenção dele.
- Dois control planes no mesmo Docker precisam de `CP_INSTANCE_ID`.
- O tamanho é uma estimativa: camadas divididas com imagens em uso não contam, e as divididas entre imagens da lista contam uma vez.
- Voltar a uma versão antiga de um blueprint exige construí-la de novo.
