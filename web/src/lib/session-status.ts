/**
 * Regras de status das sessões exibidas na interface.
 *
 * Na Fase 0 o status vem só da atividade da tela (registrada pelo tmux):
 * "ativa" quando houve saída recente, "ociosa" quando parou há pouco e
 * "parada" quando não há atividade há muito tempo.
 */

export type SessionStatus = "active" | "idle" | "stale"

/** Saída nos últimos 10 s conta como sessão ativa. */
export const ACTIVE_WINDOW_MS = 10_000
/** Sem saída há 30 min, a sessão é considerada parada. */
export const STALE_AFTER_MS = 30 * 60_000

export const STATUS_LABEL: Record<SessionStatus, string> = {
  active: "ativa",
  idle: "ociosa",
  stale: "parada",
}

/** Calcula o status a partir do instante da última atividade. */
export function sessionStatus(lastActivity: Date, now: Date): SessionStatus {
  const elapsed = now.getTime() - lastActivity.getTime()
  if (elapsed <= ACTIVE_WINDOW_MS) {
    return "active"
  }
  if (elapsed >= STALE_AFTER_MS) {
    return "stale"
  }
  return "idle"
}

/** Há saída nova se a sessão teve atividade depois da última vez que o dev a viu. */
export function hasUnseenOutput(lastActivity: Date, lastSeen: Date | undefined): boolean {
  if (!lastSeen) {
    return false
  }
  return lastActivity.getTime() > lastSeen.getTime()
}

/** Formata um instante como tempo relativo curto em português ("agora", "há 4 min"). */
export function formatRelative(date: Date, now: Date): string {
  const seconds = Math.max(0, Math.round((now.getTime() - date.getTime()) / 1000))
  if (seconds < 5) {
    return "agora"
  }
  if (seconds < 60) {
    return `há ${seconds} s`
  }
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) {
    return `há ${minutes} min`
  }
  const hours = Math.floor(minutes / 60)
  if (hours < 24) {
    return `há ${hours} h`
  }
  return `há ${Math.floor(hours / 24)} d`
}

/** Chave única de uma sessão na plataforma. */
export function sessionKey(sandboxId: string, name: string): string {
  return `${sandboxId}/${name}`
}
