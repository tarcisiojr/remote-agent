import {
  ApiError,
  type UsageDay,
  type UsagePrice,
  type UsageQuery,
  type UsageReport,
  type UsageTeam,
  type UsageTotals,
} from "./types"

const HOUR = 3600
const DAY_MS = 86_400_000

/** Quanto do dia de trabalho cada grupo usa, e com que tamanho de sandbox. */
interface Group {
  kind: UsageTeam["kind"]
  teamId?: string
  name?: string
  people: number
  hours: number
  cpus: number
  /** A parte do tempo que é de tarefas. */
  task: number
}

const PERSONAL: Group = { kind: "personal", people: 5, hours: 6, cpus: 2, task: 0.1 }
const TEAMS: Group[] = [
  { kind: "team", teamId: "team-pagamentos", name: "Pagamentos", people: 6, hours: 21, cpus: 2, task: 0.42 },
  {
    kind: "team",
    teamId: "team-plataforma",
    name: "Plataforma e ferramentas internas",
    people: 3,
    hours: 7,
    cpus: 4,
    task: 0.6,
  },
  { kind: "team", teamId: "team-catalogo", name: "Catálogo", people: 4, hours: 13, cpus: 2, task: 0.2 },
]
const GROUPS: Group[] = [...TEAMS, PERSONAL, { kind: "deleted", people: 1, hours: 1, cpus: 2, task: 0 }]
const MINE: Group = { ...PERSONAL, hours: 5 }

/** Menos no fim de semana, e um tanto diferente a cada dia, sempre igual para o mesmo dia. */
function busy(day: number): number {
  const weekday = new Date(day * DAY_MS).getUTCDay()
  return (weekday === 0 || weekday === 6 ? 0.12 : 1) * (0.7 + ((day * 37) % 60) / 100)
}

const secondsOf = (g: Group, day: number) => Math.round(g.hours * busy(day)) * HOUR

function totals(g: Group, days: number[]): UsageTotals {
  const runSeconds = days.reduce((sum, d) => sum + secondsOf(g, d), 0)
  const task = Math.round((runSeconds * g.task) / HOUR) * HOUR
  const reserve = g.task > 0.3 ? Math.round((runSeconds * 0.08) / HOUR) * HOUR : 0
  const sessions = Math.round(runSeconds / HOUR / 3)
  const autonomous = Math.round(sessions * g.task)
  const claude = Math.round(sessions * 0.7)
  const tasks = Math.round(task / HOUR / 1.5)
  const failed = Math.round(tasks * 0.08)
  const stopped = Math.round(tasks * 0.05)
  const active = Math.min(tasks - failed - stopped, 1)
  return {
    activePeople: runSeconds ? g.people : 0,
    runSeconds,
    cpuSeconds: runSeconds * g.cpus,
    memoryMbSeconds: runSeconds * g.cpus * 2048,
    byKind: { person: runSeconds - task - reserve, task, reserve },
    sessions: {
      total: sessions,
      assisted: sessions - autonomous,
      autonomous,
      byAgent: [
        { agent: "Claude Code", count: claude },
        { agent: "OpenCode", count: sessions - claude },
      ].filter((a) => a.count > 0),
    },
    tasks: { total: tasks, done: tasks - failed - stopped - active, failed, stopped, canceled: 0, active },
  }
}

function add(all: UsageTotals[], activePeople: number): UsageTotals {
  const sum = (of: (t: UsageTotals) => number) => all.reduce((n, t) => n + of(t), 0)
  const agent = (name: string) => ({
    agent: name,
    count: sum((t) => t.sessions.byAgent.find((a) => a.agent === name)?.count ?? 0),
  })
  return {
    activePeople,
    runSeconds: sum((t) => t.runSeconds),
    cpuSeconds: sum((t) => t.cpuSeconds),
    memoryMbSeconds: sum((t) => t.memoryMbSeconds),
    byKind: {
      person: sum((t) => t.byKind.person),
      task: sum((t) => t.byKind.task),
      reserve: sum((t) => t.byKind.reserve),
    },
    sessions: {
      total: sum((t) => t.sessions.total),
      assisted: sum((t) => t.sessions.assisted),
      autonomous: sum((t) => t.sessions.autonomous),
      byAgent: [agent("Claude Code"), agent("OpenCode")].filter((a) => a.count > 0),
    },
    tasks: {
      total: sum((t) => t.tasks.total),
      done: sum((t) => t.tasks.done),
      failed: sum((t) => t.tasks.failed),
      stopped: sum((t) => t.tasks.stopped),
      canceled: sum((t) => t.tasks.canceled),
      active: sum((t) => t.tasks.active),
    },
  }
}

/** O uso da demonstração, que começou a ser medido há 75 dias. */
export function demoUsageReport(q: UsageQuery, now: number): UsageReport {
  const since = Math.floor(now / DAY_MS) - 75
  const day = (date: string) => Math.floor(Date.parse(date) / DAY_MS)
  const all = Array.from({ length: day(q.to) - day(q.from) + 1 }, (_, i) => day(q.from) + i)
  const measured = all.filter((d) => d >= since)
  const base = {
    ...q,
    measuredSince: new Date(since * DAY_MS + 15 * HOUR * 1000).toISOString(),
    unknownResources: false,
  }
  const daysOf = (groups: Group[]): UsageDay[] =>
    all.map((d) => {
      const part = d < since ? [] : groups.map((g) => ({ g, seconds: secondsOf(g, d) }))
      const sum = (of: (p: (typeof part)[number]) => number) => part.reduce((n, p) => n + of(p), 0)
      return {
        date: new Date(d * DAY_MS).toISOString().slice(0, 10),
        runSeconds: sum((p) => p.seconds),
        cpuSeconds: sum((p) => p.seconds * p.g.cpus),
        memoryMbSeconds: sum((p) => p.seconds * p.g.cpus * 2048),
      }
    })

  if (q.scope === "team") {
    const group = TEAMS.find((g) => g.teamId === q.teamId)
    if (!group) {
      throw new ApiError(404, "not_found", "Time não encontrado.")
    }
    return { ...base, teamName: group.name, totals: totals(group, measured) }
  }
  if (q.scope === "me") {
    return { ...base, totals: { ...totals(MINE, measured), activePeople: undefined }, days: daysOf([MINE]) }
  }
  const teams = GROUPS.map((g) => ({ kind: g.kind, teamId: g.teamId, name: g.name, ...totals(g, measured) }))
  // Quem está em dois times conta uma vez só.
  return { ...base, totals: add(teams, measured.length ? 16 : 0), teams, days: daysOf(GROUPS) }
}

/** O mesmo uso, com o custo de cada grupo e dia. */
export function withCost(report: UsageReport, price: UsagePrice | undefined): UsageReport {
  if (!price) {
    return report
  }
  const priced = <T extends { cpuSeconds: number; memoryMbSeconds: number }>(t: T) => ({
    ...t,
    cost: Math.round((t.cpuSeconds * price.cpuHour + (t.memoryMbSeconds / 1024) * price.gbHour) / HOUR),
  })
  return {
    ...report,
    currency: price.currency,
    totals: priced(report.totals),
    days: report.days?.map(priced),
    teams: report.teams?.map(priced),
  }
}
