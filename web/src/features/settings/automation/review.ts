import type { CodeReview, TriggerReview } from "@/lib/api"

export type ReviewChoice = "off" | "open" | "push"

export const REVIEW_OPTIONS: readonly { value: ReviewChoice; label: string; help: string }[] = [
  { value: "off", label: "Não revisar", help: "O agente só trabalha nas tarefas." },
  {
    value: "open",
    label: "Ao abrir e a pedido",
    help: "Quando um MR ou PR abre ou sai de rascunho, e quando alguém que aciona o agente comenta o pedido.",
  },
  { value: "push", label: "Também a cada push", help: "Além de ao abrir e a pedido, revisa de novo a cada push." },
]

export const reviewChoice = (review?: TriggerReview | null): ReviewChoice =>
  !review ? "off" : review.everyPush ? "push" : "open"

export const reviewOf = (choice: ReviewChoice): TriggerReview | undefined =>
  choice === "off" ? undefined : { everyPush: choice === "push" }

export function reviewSummary(review?: TriggerReview | null): string {
  if (!review) return "Não revisa MRs e PRs"
  return review.everyPush ? "Revisa MRs e PRs a cada push" : "Revisa MRs e PRs ao abrir e a pedido"
}

export const REVIEW_STATES: Record<CodeReview["state"], string> = {
  waiting: "na fila",
  starting: "preparando",
  running: "lendo",
  publishing: "comentando",
  done: "publicada",
  failed: "não terminou",
}
