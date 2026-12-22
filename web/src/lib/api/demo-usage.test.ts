import { describe, expect, it } from "vitest"

import { demoUsageReport } from "./demo-usage"
import type { UsageQuery } from "./types"

const now = Date.parse("2026-12-20T12:00:00Z")
const query: UsageQuery = { scope: "organization", from: "2026-09-22", to: "2026-12-20", timeZone: "UTC" }

describe("uso da demonstração", () => {
  it("os dias e os times fecham com o total, e nada há antes da medição", () => {
    const { totals, days = [], teams = [], measuredSince } = demoUsageReport(query, now)
    const sum = (all: { cpuSeconds: number }[]) => all.reduce((n, x) => n + x.cpuSeconds, 0)
    expect(days).toHaveLength(90)
    expect(sum(days)).toBe(totals.cpuSeconds)
    expect(sum(teams)).toBe(totals.cpuSeconds)
    expect(days.filter((d) => d.date < measuredSince.slice(0, 10)).every((d) => d.runSeconds === 0)).toBe(true)
    expect(totals.byKind.person + totals.byKind.task + totals.byKind.reserve).toBe(totals.runSeconds)
  })

  it("o próprio uso não conta pessoas, e o de um time não traz os dias", () => {
    expect(demoUsageReport({ ...query, scope: "me" }, now).totals.activePeople).toBeUndefined()
    const team = demoUsageReport({ ...query, scope: "team", teamId: "team-pagamentos" }, now)
    expect(team).toMatchObject({ teamName: "Pagamentos", totals: { activePeople: 6 } })
    expect(team.days).toBeUndefined()
    expect(() => demoUsageReport({ ...query, scope: "team", teamId: "outro" }, now)).toThrow("Time não encontrado")
  })

  it("antes da medição, nada", () => {
    const { totals } = demoUsageReport({ ...query, from: "2026-08-01", to: "2026-08-31" }, now)
    expect(totals).toMatchObject({ activePeople: 0, runSeconds: 0, tasks: { total: 0 } })
  })
})
