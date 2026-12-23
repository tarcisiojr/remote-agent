# 0054 — O cluster confere a assinatura das imagens, com o Kyverno que ele já tem

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

As imagens publicadas são assinadas com o cosign, sem chave ([guia](../operations/versoes.md#conferir-a-assinatura)), e a plataforma assina no banco as que ela constrói ([ADR 0026](0026-verificacao-e-assinatura-das-imagens.md)). Mas quem confere é uma pessoa, antes de instalar, ou o control plane, antes de criar a sandbox. Quem consegue criar um pod sem passar por ele roda o que quiser, e uma troca no registry só aparece se alguém conferir.

A conferência precisa ser do cluster, antes de o pod existir. O Kubernetes não a faz sozinho: a `ValidatingAdmissionPolicy` não acessa a rede e só compara endereço e digest.

## Decisão

- **Uma opção do chart, `imageSignatures`, desligada.** Ligada, instala uma `ImageValidatingPolicy` do **Kyverno 1.20 ou mais novo**. O chart não instala o Kyverno, que é do cluster inteiro e de quem o administra: sem ele, a instalação falha e diz o que falta.
- **Vale nos dois namespaces**, o da plataforma e o das sandboxes, para contêineres de todo tipo e para as imagens montadas como volume, que é como os agentes e o navegador entram.
- **Tudo por digest, e o que não é conhecido é recusado.** São três grupos:

  | Imagens | O que se exige |
  |---|---|
  | Da plataforma (`images.*`) | A assinatura do workflow que as publicou, ou da chave de quem as assinou de novo |
  | Construídas na instalação, no registry do cluster | O endereço e o digest |
  | De terceiros (agentes, navegador, verificador, registry e as que a instalação declarar) | O repositório e o digest |

- **A assinatura da ADR 0026 não serve aqui.** Ela fica no banco, em formato próprio, e cobre dados que o cluster não tem. O endereço e o digest garantem que o conteúdo não muda depois de escolhido, mas **não provam quem o construiu**. Isso segue sendo conferido pelo control plane.
- **O StatefulSet e o Deployment também são conferidos**, e não só o pod. Retomar uma sandbox recusada dá o erro na hora, em vez de esperar o prazo de um pod que nunca nasce. E uma atualização recusada não derruba o control plane que está no ar.
- **Falha fechada, só no que é novo.** Sem resposta do Kyverno, nada nasce nem retoma nos dois namespaces. O que já roda continua, e suspender e apagar não passam pela conferência: uma falha do controlador não prende recursos nem pessoas.
- **A identidade aceita é a do workflow em qualquer tag de versão**, e não a de uma versão. A política em vigor durante a atualização é a antiga, e ela precisa aceitar as imagens novas. O chart publicado traz a identidade do repositório que o publicou, também num fork.
- **`auditOnly` relata sem impedir**, para quem já tem sandboxes.

## Alternativas consideradas

- **Sigstore policy-controller:** é o projeto de referência, mas a versão 0.15 só confere atestações no formato atual do cosign, e não assinaturas, que é o que publicamos. Também não documenta imagens montadas como volume.
- **Só o Kubernetes** (`ValidatingAdmissionPolicy`): sem dependência e sem o que cair, mas não confere assinatura. É o que `sandboxes.requireDigest` já faz, e continua para quem não tem o Kyverno.
- **Um webhook nosso:** seria código de segurança a manter, igual ao que já existe, e mais uma peça que para a plataforma ao cair.
- **A política antiga do Kyverno** (`ClusterPolicy` com `verifyImages`): está em desuso no próprio Kyverno.
- **Assinar com o cosign o que a instalação constrói:** faria o cluster conferir também essas. Exige guardar a assinatura no registry, entregar a chave pública à política e trocar as duas juntas. Fica para depois.
- **Trocar a etiqueta pelo digest na admissão:** a etiqueta passaria sem ninguém escolher o conteúdo. É recusada.

## Consequências

- O Kyverno entra no caminho de criar, retomar e atualizar. Com uma réplica só, reiniciá-lo já interrompe isso.
- Sem a internet, a chave pública própria é o caminho sem ressalvas. Com a identidade do workflow, o Kyverno busca as chaves do Sigstore; as alternativas estão no [guia](../operations/assinatura-no-cluster.md#sem-saída-para-a-internet).
- Uma sandbox criada por etiqueta, ou de um endereço que saiu dos valores, não retoma.
- Quem pode criar uma `PolicyException` ou mexer no Kyverno passa por cima da política. Ela protege de quem alcança os namespaces, e não de quem administra o cluster.
- O teste automático usa o Kyverno de verdade e um Sigstore simulado, para não depender do público. Com o público e as imagens da 0.6.0, a prova foi feita à mão.
