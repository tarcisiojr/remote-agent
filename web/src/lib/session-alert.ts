import type { SessionInfo } from "@/lib/api"

/** Motivo pelo qual uma sessão precisa da pessoa, informado pelo agente. */
export type AlertKind = "approval" | "question" | "plan" | "error" | "done" | "suggestion"

export interface SessionAlertView {
  kind: AlertKind
  text: string
  /** Desde quando; de uma sugestão, a lista não conta. */
  at?: Date
  /** O agente está parado até a pessoa agir; "terminou" só informa. */
  waiting: boolean
}

/** Frase curta de cada motivo, para linhas e avisos. */
export const ALERT_LABEL: Record<AlertKind, string> = {
  approval: "pede permissão",
  question: "fez uma pergunta",
  plan: "plano para aprovar",
  error: "parou com erro",
  done: "terminou",
  suggestion: "sugestão para ler",
}

/** Erros que o Claude Code informa ao parar, no que a pessoa pode fazer. */
const ERROR_TEXT: Record<string, string> = {
  authentication_failed: "O login do agente expirou. Digite /login na sessão.",
  oauth_org_not_allowed: "A organização não permite este login.",
  billing_error: "Há um problema de cobrança na conta do agente.",
  rate_limit: "O limite de uso da conta foi atingido.",
  overloaded: "O serviço do agente está sobrecarregado.",
  server_error: "O serviço do agente falhou.",
  model_not_found: "O modelo escolhido não está disponível.",
  max_output_tokens: "A resposta passou do tamanho máximo.",
}

/**
 * Alerta a exibir. O aviso de que terminou some depois que a pessoa vê a
 * sessão; os que esperam uma ação ficam até ela acontecer.
 */
export function toAlertView(alert: SessionInfo["alert"], seenAt: Date | undefined): SessionAlertView | undefined {
  if (!alert || !(alert.kind in ALERT_LABEL) || alert.kind === "suggestion") {
    return undefined // o último é da plataforma: a sandbox não o informa
  }
  const kind = alert.kind as AlertKind
  const at = new Date(alert.at)
  if (kind === "done" && seenAt && seenAt >= at) {
    return undefined
  }
  const text = kind === "error" ? (ERROR_TEXT[alert.text ?? ""] ?? alert.text ?? "") : (alert.text ?? "")
  return { kind, text, at, waiting: kind !== "done" }
}

/** Alerta de que há sugestões de quem acompanha. O que o agente espera vem antes. */
export function withSuggestions(alert: SessionAlertView | undefined, count = 0): SessionAlertView | undefined {
  if (count === 0 || alert?.waiting) {
    return alert
  }
  const text = `${count === 1 ? "Uma sugestão espera" : `${count} sugestões esperam`} a sua resposta.`
  return { kind: "suggestion", text, waiting: true }
}

const SECRET_REQUEST = /^Pede a variável ([A-Z_][A-Z0-9_]{0,63})(?::|$)/

/**
 * Nome da variável que o agente pediu com request_secret, para levar a pessoa
 * direto ao formulário. O texto vem do agentd ("Pede a variável NOME: motivo").
 */
export function requestedSecret(alert: SessionAlertView | undefined): string | null {
  if (alert?.kind !== "question") {
    return null
  }
  return SECRET_REQUEST.exec(alert.text)?.[1] ?? null
}
