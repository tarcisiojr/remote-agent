/**
 * Protocolo do fluxo de terminal entre navegador e Relay (ver internal/protocol).
 * Frames binários carregam bytes do terminal; frames de texto carregam controle.
 */

import { API_BASE } from "./api/http-api"

/** Código de fechamento usado pelo Relay quando a sandbox não responde a tempo. */
export const CLOSE_TRY_AGAIN_LATER = 1013
/** Fechamento normal: o processo do terminal terminou. */
export const CLOSE_NORMAL = 1000

/** O acesso de quem acompanha acabou, ou a sessão acabou: o motivo vem no texto. */
export const CLOSE_ACCESS_ENDED = 4403
export const CLOSE_SESSION_ENDED = 4404
/** Só o controle acabou: a pessoa volta a acompanhar. */
export const CLOSE_CONTROL_ENDED = 4410
/** A sandbox é de antes do acompanhamento de sessões. */
export const CLOSE_UNSUPPORTED = 4409
/** Gente ou janela demais na mesma sessão: só dá quando alguém sair. */
export const CLOSE_FULL = 4429

/** Os limites de protocol.ValidSize. */
const validSize = (n: unknown): n is number => Number.isInteger(n) && Number(n) >= 1 && Number(n) <= 1000

/** Espera entre um texto e o Enter que o confirma: juntos, o agente os lê como uma colagem. */
export const ENTER_DELAY_MS = 150

/** Mensagem de redimensionamento do terminal. */
export function resizeMessage(cols: number, rows: number): string {
  return JSON.stringify({ type: "resize", cols, rows })
}

/** Monta a URL WebSocket do terminal de uma sessão, relativa à página atual. */
export function terminalUrl(
  location: Pick<Location, "protocol" | "host">,
  sandboxId: string,
  session: string,
  cols: number,
  rows: number
): string {
  const scheme = location.protocol === "https:" ? "wss:" : "ws:"
  const path = `${API_BASE}/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions/${encodeURIComponent(session)}/terminal`
  return `${scheme}//${location.host}${path}?cols=${cols}&rows=${rows}`
}

/** URL WebSocket da sessão que um convite deixa ver, ou conduzir. O tamanho é o da tela do dono. */
export function watchUrl(
  location: Pick<Location, "protocol" | "host">,
  shareId: string,
  channel: "terminal" | "control"
): string {
  const scheme = location.protocol === "https:" ? "wss:" : "ws:"
  return `${scheme}//${location.host}${API_BASE}/v1/shared-sessions/${encodeURIComponent(shareId)}/${channel}?notices=recording`
}

/** O tamanho da tela do dono, se a mensagem de controle for essa. */
export function parseSize(message: string): { cols: number; rows: number } | null {
  try {
    const { type, cols, rows } = JSON.parse(message) as { type?: string; cols?: unknown; rows?: unknown }
    return type === "size" && validSize(cols) && validSize(rows) ? { cols, rows } : null
  } catch {
    return null
  }
}

/** Se a sessão está sendo gravada, se a mensagem de controle for essa. */
export function parseRecording(message: string): boolean | null {
  try {
    const { type, on } = JSON.parse(message) as { type?: string; on?: unknown }
    return type === "recording" ? on === true : null
  } catch {
    return null
  }
}

/**
 * Coloca um caminho entre aspas simples para digitá-lo no shell com segurança.
 * Aspas simples internas viram '\'' (fecha, aspa escapada, reabre).
 */
export function quoteForShell(path: string): string {
  return `'${path.replaceAll("'", `'\\''`)}'`
}

/** Espera de reconexão: 1 s, 2 s, 4 s… até 15 s. */
export function reconnectDelay(attempt: number): number {
  return Math.min(15_000, 1000 * 2 ** Math.max(0, attempt))
}

/** Texto de um pedido de cópia (OSC 52: "alvo;base64"), ou null se não for um. */
export function decodeClipboard(payload: string): string | null {
  const data = payload.slice(payload.indexOf(";") + 1)
  if (!data || data === "?") {
    return null
  }
  try {
    return new TextDecoder().decode(Uint8Array.from(atob(data), (c) => c.charCodeAt(0)))
  } catch {
    return null
  }
}
