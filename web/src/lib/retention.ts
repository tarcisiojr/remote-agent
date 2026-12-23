import type { Retention, RetentionEffect } from "./api"

const YEAR = 365

/** Os prazos oferecidos, em dias; 0 guarda para sempre. */
export const AUDIT_DAYS = [180, YEAR, 2 * YEAR, 3 * YEAR, 5 * YEAR, 0]
export const TASK_DAYS = [30, 90, 180, YEAR, 2 * YEAR, 0]
export const USAGE_DAYS = [91, 180, YEAR, 400, 2 * YEAR, 0]

const NUMBER = new Intl.NumberFormat("pt-BR")
const count = (n: number, one: string, many: string) => `${NUMBER.format(n)} ${n === 1 ? one : many}`

/** Um prazo em palavras: anos inteiros viram anos. */
export function daysText(days: number): string {
  if (days === 0) return "Para sempre"
  if (days % YEAR === 0) return count(days / YEAR, "ano", "anos")
  return count(days, "dia", "dias")
}

/** Opções de prazo a partir do mínimo, com o que vale hoje e o padrão entre elas. */
export function daysOptions(presets: number[], min: number, current: number, standard: number) {
  const rank = (days: number) => days || Number.MAX_SAFE_INTEGER
  return [...new Set([...presets, min, current, standard])]
    .filter((days) => days === 0 || days >= min)
    .sort((a, b) => rank(a) - rank(b))
    .map((days) => ({ value: String(days), label: daysText(days) + (days === standard ? " (padrão)" : "") }))
}

/** O que a próxima limpeza apagaria, um item por tipo de registro. */
export function retentionTexts(e: RetentionEffect): string[] {
  return [
    e.audit && count(e.audit, "registro da auditoria", "registros da auditoria"),
    e.tasks && count(e.tasks, "tarefa ou revisão encerrada", "tarefas e revisões encerradas"),
    e.usage && count(e.usage, "registro de execução", "registros de execução"),
  ].filter((text) => text !== 0)
}

export const sameDays = (a: Retention, b: Retention) =>
  a.auditDays === b.auditDays && a.taskDays === b.taskDays && a.usageDays === b.usageDays
