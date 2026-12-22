import type { BoardChoice, Flow, FlowStage } from "@/lib/api"

/** As etapas como a pessoa as vê. */
export const STAGE_NAMES: Record<FlowStage, string> = {
  queue: "Fila",
  working: "Trabalhando",
  waiting: "Esperando resposta",
  review: "Em revisão",
  done: "Concluída",
  failed: "Falhou",
}

/** O que leva o cartão a cada etapa; change é "MR" ou "PR". */
export const stageHints = (change: string): { stage: FlowStage; when: string }[] => [
  { stage: "queue", when: "Você põe o cartão aqui, e o agente começa" },
  { stage: "working", when: "O agente começou ou retomou" },
  { stage: "waiting", when: "O agente fez uma pergunta" },
  { stage: "review", when: `O ${change} foi aberto` },
  { stage: "done", when: `O ${change} foi aceito, ou você concluiu` },
  { stage: "failed", when: "A tarefa não pôde continuar" },
]

export type StageColumns = Partial<Record<FlowStage, string>>

/** O ponto de partida: o que está salvo neste quadro ou as colunas de nome parecido. */
export function initialStages(board: BoardChoice, flow: Flow | null): StageColumns {
  if (flow?.boardId !== board.id) return board.suggested
  const known = Object.entries(flow.stages).filter(([, saved]) => board.columns.some((c) => c.id === saved.id))
  return Object.fromEntries(known.map(([stage, saved]) => [stage, saved.id]))
}
