import type { QueueItem } from "@/lib/api"

export const DEFAULT_WAIT_DAYS = 35
export const MAX_WAIT_DAYS = 90

const DATE = new Intl.DateTimeFormat("pt-BR", { day: "numeric", month: "long" })

export const waitSummary = (days: number) => `Espera na fila até ${days === 1 ? "1 dia" : `${days} dias`}`

export interface QueueLine {
  triggerId: string
  name: string
  items: QueueItem[]
}

/** Uma fila por gatilho, na ordem de quem espera há mais tempo. */
export function queueLines(items: QueueItem[]): QueueLine[] {
  const lines = new Map<string, QueueLine>()
  for (const item of items) {
    const line = lines.get(item.triggerId) ?? { triggerId: item.triggerId, name: item.triggerName, items: [] }
    line.items.push(item)
    lines.set(item.triggerId, line)
  }
  return [...lines.values()]
}

/** O repositório sem o endereço do servidor; o nome de uma ferramenta fica como está. */
export const lineName = (name: string) =>
  /^https?:\/\//.test(name) ? name.replace(/^https?:\/\/[^/]+\//, "").replace(/\.git$/, "") : name

/** O que espera: a issue "#12", a "Revisão do MR !7" ou, sem número, "Tarefa". */
export function queueKind({ kind, number, url = "" }: QueueItem): string {
  if (kind === "task") return number ? `#${number}` : "Tarefa"
  const change = `${url.includes("/pull/") ? "PR #" : "MR !"}${number}`
  return kind === "review" ? `Revisão do ${change}` : `CI do ${change}`
}

/** Até quando ela espera. */
export const queueDeadline = ({ deadline }: QueueItem) =>
  deadline ? `sai da fila em ${DATE.format(new Date(deadline))}` : undefined
