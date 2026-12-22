import type { UsageDay, UsageReport } from "./api/types"

export type UsagePeriod = "7" | "30" | "90" | "last-month"

export const USAGE_PERIODS: readonly { value: UsagePeriod; label: string }[] = [
  { value: "7", label: "Últimos 7 dias" },
  { value: "30", label: "Últimos 30 dias" },
  { value: "90", label: "Últimos 90 dias" },
  { value: "last-month", label: "Mês passado" },
]

/** O fuso do navegador; sem um que a plataforma conheça, UTC. */
export function browserTimeZone(): string {
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
  return !zone || zone === "Etc/Unknown" ? "UTC" : zone
}

/** O nome do fuso por extenso, como "Horário Padrão de Brasília". */
export function timeZoneName(timeZone: string, now: Date): string {
  const parts = new Intl.DateTimeFormat("pt-BR", { timeZone, timeZoneName: "long" }).formatToParts(now)
  return parts.find((p) => p.type === "timeZoneName")?.value ?? timeZone
}

/** O dia de um instante num fuso, como AAAA-MM-DD. */
export function dayIn(timeZone: string, at: Date): string {
  return new Intl.DateTimeFormat("en-CA", { timeZone, dateStyle: "short" }).format(at)
}

// As contas com dias são em UTC, onde todos têm 24 horas.
const utc = (day: string) => new Date(`${day}T00:00:00Z`)
const iso = (date: Date) => date.toISOString().slice(0, 10)

/** O primeiro e o último dia de um período, os dois incluídos. */
export function periodRange(period: UsagePeriod, timeZone: string, now: Date): { from: string; to: string } {
  const today = utc(dayIn(timeZone, now))
  if (period === "last-month") {
    const month = (offset: number, day: number) =>
      iso(new Date(Date.UTC(today.getUTCFullYear(), today.getUTCMonth() + offset, day)))
    return { from: month(-1, 1), to: month(0, 0) }
  }
  const from = new Date(today)
  from.setUTCDate(from.getUTCDate() - Number(period) + 1)
  return { from: iso(from), to: iso(today) }
}

const DAY = new Intl.DateTimeFormat("pt-BR", { day: "numeric", month: "long", timeZone: "UTC" })
const DAY_AND_YEAR = new Intl.DateTimeFormat("pt-BR", { dateStyle: "long", timeZone: "UTC" })
const SHORT_DAY = new Intl.DateTimeFormat("pt-BR", { day: "2-digit", month: "2-digit", timeZone: "UTC" })

export const formatDay = (day: string) => DAY.format(utc(day))
export const formatDayAndYear = (day: string) => DAY_AND_YEAR.format(utc(day))
export const formatShortDay = (day: string) => SHORT_DAY.format(utc(day))

const NUMBER = new Intl.NumberFormat("pt-BR", { maximumFractionDigits: 1 })
const PERCENT = new Intl.NumberFormat("pt-BR", { style: "percent", maximumFractionDigits: 0 })

/** Segundos (ou vCPU·s) em horas, com uma casa. O que é pouco não aparece como zero. */
export function formatHours(seconds: number): string {
  const hours = seconds / 3600
  return hours > 0 && hours < 0.05 ? "< 0,1" : NUMBER.format(hours)
}

/** MB·s em GB·h. */
export const formatGBHours = (mbSeconds: number) => formatHours(mbSeconds / 1024)

export const formatShare = (part: number, whole: number) => {
  const share = whole > 0 ? part / whole : 0
  return share > 0 && share < 0.005 ? "< 1%" : PERCENT.format(share)
}

export const formatCount = (n: number) => NUMBER.format(n)

/** "1 sessão", "3 sessões". */
export const count = (n: number, one: string, many: string) => `${formatCount(n)} ${n === 1 ? one : many}`

/** Nada aconteceu no período. */
export function isUnused({ totals }: UsageReport): boolean {
  return totals.runSeconds === 0 && totals.sessions.total === 0 && totals.tasks.total === 0
}

/** O dia em que a medição começou, se o período pede antes dele. */
export function measuredFrom({ measuredSince, from, timeZone }: UsageReport): string | undefined {
  const day = dayIn(timeZone, new Date(measuredSince))
  return day > from ? day : undefined
}

/** Uma barra: um dia, ou os dias de uma semana somados. */
export interface UsagePoint extends Omit<UsageDay, "date"> {
  from: string
  to: string
}

const WEEK = 7

/**
 * Os pontos do gráfico. Em semanas, elas contam do último dia para trás: a mais
 * recente é inteira, e a que sobra incompleta é a primeira.
 */
export function usagePoints(days: UsageDay[], weekly: boolean): UsagePoint[] {
  const size = weekly ? WEEK : 1
  const points: UsagePoint[] = []
  for (let end = days.length; end > 0; end -= size) {
    const group = days.slice(Math.max(0, end - size), end)
    const sum = (of: (d: UsageDay) => number) => group.reduce((total, d) => total + of(d), 0)
    points.unshift({
      from: group[0].date,
      to: group[group.length - 1].date,
      runSeconds: sum((d) => d.runSeconds),
      cpuSeconds: sum((d) => d.cpuSeconds),
      memoryMbSeconds: sum((d) => d.memoryMbSeconds),
    })
  }
  return points
}

/** "3 de março", ou "3 a 9 de março" numa semana. */
export function pointLabel({ from, to }: UsagePoint): string {
  if (from === to) {
    return formatDay(from)
  }
  return from.slice(0, 7) === to.slice(0, 7)
    ? `${utc(from).getUTCDate()} a ${formatDay(to)}`
    : `${formatDay(from)} a ${formatDay(to)}`
}

/** O topo do eixo: o primeiro número redondo que cabe o maior valor. */
export function axisTop(max: number): number {
  if (max <= 0) {
    return 1
  }
  const scale = 10 ** Math.floor(Math.log10(max))
  return ([1, 2, 5, 10].find((step) => max <= step * scale) ?? 10) * scale
}
