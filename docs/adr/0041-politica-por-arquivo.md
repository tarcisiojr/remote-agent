# 0041 — Política de segurança por arquivo e perfis prontos

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

As regras de segurança da organização ficam em três lugares: a política da organização, a dos tokens de API e a dos perfis e skills. Quem opera mais de uma instalação as repete à mão, e quem quer fechar tudo percorre várias telas, sem ver o conjunto antes. Uma troca em lote também pode afrouxar uma regra sem ninguém perceber.

## Decisão

- **Um documento com formato, versão e escopo** reúne as três políticas (`policyfile`). A leitura e a gravação das três acontecem numa transação, com uma revisão própria.
- **Os perfis prontos são dois desses arquivos**, embutidos no binário, e passam pelo mesmo caminho de um arquivo enviado. O Padrão tem de ser igual ao de uma instalação nova, e um teste confere.
- **Comparar e aplicar são dois pedidos.** O control plane decide se cada regra abre, fecha ou só muda, e aplicar exige a revisão da comparação, que resume as regras de antes e as do arquivo: não dá para aplicar outra coisa com ela. A interface não calcula nada disso.
- **Tudo ou nada.** O que a plataforma não entende recusa o arquivo inteiro. A regra ausente mantém o valor atual, e a comparação a mostra.
- **Uma regra nova não fica de fora em silêncio.** Os testes falham enquanto um campo das três políticas não estiver no arquivo e no Padrão, ou na lista do que fica de fora, com o motivo; enquanto o Restrito não o fechar nem o registrar como mantido; e enquanto a tela não tiver o nome dele e o que causa abrir, fechar ou mudar.
- **Só o que muda é gravado.** Uma regra que ninguém escolheu e já tem o valor do arquivo continua sem escolha, e a política (organização, tokens ou perfis) que não muda não é tocada.
- **A auditoria entra na mesma transação.** Sem ela gravada, as regras não mudam, e fechar a aba depois não a perde.
- **Só quem administra, e pelo navegador.** Tokens de API são recusados também para exportar, porque já não leem essas regras.

## Alternativas consideradas

- **Aplicar num pedido só, com um aviso depois:** quem aplica descobriria tarde o que abriu.
- **Regra ausente volta ao padrão:** um arquivo de uma versão anterior mudaria, sem dizer, regras que ele nem conhece.
- **Ignorar regras desconhecidas:** um erro de digitação deixaria aberta uma regra que a pessoa pensa ter fechado.
- **Incluir rede, repositórios e limites:** dependem da instalação, e o arquivo levaria endereços internos para fora.
- **Perfis como um modo gravado:** as regras mudam uma a uma depois, e o nome passaria a mentir.

## Consequências

- Uma regra de segurança nova exige um valor nos perfis e um texto na tela, além do que o ADR 0023 já pede.
- Uma mudança incompatível no documento exige outra versão, e a leitura da anterior.
- A política de um time ainda não tem arquivo. O campo `scope` já a distingue, e um arquivo com outro escopo é recusado.
