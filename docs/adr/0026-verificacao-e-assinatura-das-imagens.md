# 0026 — Imagens usadas pelo conteúdo, assinadas e verificadas

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

Um blueprint com Dockerfile vira uma imagem, e um agente cadastrado, outra. Quem abre uma sandbox dela roda, com a própria conta e os próprios segredos, o que outra pessoa ou um agente escolheu instalar. Três coisas faltavam:

- **Saber que é a mesma imagem.** A plataforma guardava só a etiqueta. O registry do cluster não tem senha: quem chegasse a ele, ou ao banco, trocaria o conteúdo sem ninguém notar.
- **Saber o que há nela.** Um pacote com falha conhecida entrava sem aviso.
- **Decidir.** Impedir tudo o que tem falha pararia qualquer instalação: a imagem base de um Debian comum tem centenas, e a maioria não tem correção.

## Decisão

**A imagem é a do digest.** Toda sandbox nova usa o conteúdo exato que foi construído (`@sha256:…` no Kubernetes, o ID no Docker), nunca a etiqueta. O chart pode fazer o cluster recusar o resto (`sandboxes.requireDigest`).

**A plataforma assina o que constrói.** A assinatura (ECDSA P-256) cobre o digest, o repositório da imagem, o blueprint ou agente, a versão e os arquivos de que ela saiu, com uma chave que nasce no cofre. Ela é conferida antes de criar a sandbox: trocar a linha no banco não basta, e copiar uma assinatura de outro blueprint também não. A assinatura do agente não cobre os passos da instalação, porque uma instalação nova em curso não muda a imagem que está em uso. Uma chave trocada assina tudo de novo; uma que vazou deixa de valer na hora, e cada imagem precisa ser construída outra vez.

**As que já existiam são assinadas uma vez**, na primeira partida depois de atualizar, e aparecem marcadas assim. Só as linhas que a migração marcou são aceitas, e o cofre guarda que isso já foi feito.

**Quem cita a imagem da plataforma não depende dela ficar a mesma.** Um blueprint salvo de uma sandbox sem imagem própria acompanha a de cada momento, e o que a cita pelo nome tem a assinatura da escolha: trocar a imagem da plataforma não o invalida.

**O Trivy verifica cada imagem num contêiner isolado**, sem rede, sem credencial e com limite de memória e de tempo: a imagem pode ser hostil. O resultado é guardado por conteúdo, e as imagens em vigor são verificadas de novo toda semana.

**A organização escolhe o que impede, e o time só aperta** ([ADR 0023](0023-politicas-de-seguranca.md)):

- Por padrão, impedem as falhas **críticas que têm correção**. Sem correção, impedir não faria ninguém mais seguro, só parado.
- **O que já vem da imagem da plataforma aparece separado e não impede.** Quem escreve o blueprint não tem como corrigir; atualizar a plataforma, sim.
- A versão impedida não passa a valer, e a anterior continua.
- Uma falha que só se conhece com a imagem em uso avisa na hora quem cuida do blueprint ou administra os agentes, e só impede 7 dias depois. Um anúncio à noite não pode parar todo mundo de manhã.
- **As falhas nunca impedem retomar uma sandbox:** ali está o trabalho de alguém. Se o ambiente precisa ser refeito, só a assinatura é conferida. Se ela não conferir, a sandbox continua suspensa, com tudo no volume, até alguém resolver.
- **Um agente impedido fica de fora, e não para os outros.** A sandbox nova nasce sem ele, e só é recusada a que nasceria para ele.

**O que não foi verificado diz isso, e nunca parece estar tudo bem.** Sem verificador, sem base ou com a base de mais de 7 dias, o resultado é "não verificada", com o motivo. Impedir nesse caso é outra regra, que nasce desligada: uma falha de rede do lado de fora pararia a instalação.

**Uma exceção tem motivo, autor e prazo**, de até 90 dias, e vale para uma falha num pacote, num blueprint ou em todas as imagens. Só o administrador registra. Ela vence sozinha.

**Atualizar não impede ninguém:** a migração grava "só avisar" onde já há pessoas.

**A base de falhas sai por uma porta própria do proxy**, com uma lista curta que as sandboxes não alcançam. O `ghcr.io` também aceita envio: liberá-lo para as sandboxes abriria um caminho de vazamento.

## Alternativas consideradas

- **Cosign, com a assinatura no registry:** exige um registry, que o ambiente local não tem, e o cosign confere o digest, mas não que ele é daquele blueprint e daquela versão. O chart e as imagens publicadas continuam com ele.
- **Conferir a assinatura no cluster**, com Kyverno ou parecido: é uma barreira a mais, e fica para depois. O digest exigido na admissão já impede a troca no registry.
- **Dar ao verificador o socket do Docker:** é dar a máquina a um programa que lê conteúdo hostil.
- **Exportar a imagem para um arquivo e verificar o arquivo:** copia vários gigabytes a cada verificação. No Docker, a imagem é montada só para leitura, pelo ID; no Kubernetes, o verificador a lê do registry.
- **`CAP_DAC_READ_SEARCH` no verificador do Docker**, para ler arquivos que não são de todos: com ela, `open_by_handle_at` alcança arquivos fora do contêiner. Ele fica só com `CAP_DAC_OVERRIDE`, sobre um sistema de arquivos montado para leitura.
- **Verificar durante o build:** só valeria para aquele dia. As falhas aparecem depois.
- **Impedir por padrão também o que não tem correção, ou o que vem da base:** na prática, todo mundo desligaria a regra.

## Consequências

- A base ocupa uns 3,3 GB, e o dobro enquanto é trocada. Sem espaço, a antiga continua, com aviso.
- O verificador acredita no que a imagem declara. Um Dockerfile mal-intencionado pode esconder um pacote: isto encontra descuido, não ataque. O isolamento da sandbox continua sendo a barreira.
- Sem o cofre, nada é assinado, e o digest ainda é conferido.
- Quem administra o cofre e o banco ao mesmo tempo pode assinar o que quiser.
- As imagens precisam do cofre para abrir a primeira sandbox depois de uma partida do control plane; daí em diante a chave fica em memória.
- Como operar: [segurança dos blueprints](../operations/seguranca-blueprints.md).
