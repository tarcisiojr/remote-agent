import type { Playbook } from "./types"

/** Os exemplos da demonstração; os de verdade vêm do servidor. */
export const DEMO_PLAYBOOKS: Playbook[] = [
  {
    name: "Corrigir um defeito",
    description: "Reproduz o defeito com um teste, acha a causa e corrige.",
    text: `Corrija este defeito.

**O que acontece:** {{sintoma}}

**Gravidade:** {{gravidade}}

1. Reproduza o defeito com um teste que falhe. Se não conseguir, pare e diga o que faltou.
2. Ache a causa, e não só o lugar onde ela aparece.
3. Faça a menor mudança que resolve a causa.`,
    fields: [
      { key: "sintoma", label: "O que acontece", type: "text", required: true },
      {
        key: "gravidade",
        label: "Gravidade",
        type: "choice",
        options: ["baixa", "média", "alta"],
        required: true,
        initial: "média",
      },
    ],
  },
  {
    name: "Atualizar uma dependência",
    description: "Sobe a versão de uma biblioteca, ajusta o código e abre um MR.",
    text: `Atualize a dependência {{dependencia}} para {{versao}}.

1. Leia as notas de todas as versões entre a atual e a nova.
2. Ajuste o código onde ela é usada.
3. Rode os testes e abra um MR só com esta atualização.`,
    fields: [
      { key: "dependencia", label: "Dependência", type: "text", required: true },
      { key: "versao", label: "Versão", type: "text", required: false, initial: "a versão estável mais recente" },
    ],
  },
]
