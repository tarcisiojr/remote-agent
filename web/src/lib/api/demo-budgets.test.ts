import { expect, it } from "vitest"

import { createDemoApi } from "./demo-api"
import { demoBudgets } from "./demo-budgets"
import type { UsagePrice } from "./types"

const api = () => demoBudgets(() => Date.parse("2026-12-20T12:00:00Z"))

it("a demonstração traz um time perto, um que passou e um sem orçamento", async () => {
  const { price, teams } = await api().getBudgets()
  expect(price?.currency).toBe("BRL")
  const [near, over, none] = teams.map((t) => t.amount && (t.spent ?? 0) / t.amount)
  expect(near).toBeCloseTo(0.82, 1)
  expect(over).toBeGreaterThan(1)
  expect(none).toBeUndefined()
  expect(teams[0].month).toBe("2026-12")
})

it("o time que impede e atingiu a verba não cria sandboxes, até ela aumentar", async () => {
  const demo = createDemoApi({ now: () => Date.parse("2026-12-20T12:00:00Z"), activityRate: 0 })
  const teamId = "team-pagamentos"
  expect((await demo.getPolicy(teamId)).budget).toBeUndefined()
  await demo.setTeamBudget(teamId, { amount: 1, block: true })
  expect((await demo.getPolicy(teamId)).budget).toEqual({ month: "2026-12", returnsOn: "2027-01-01" })
  await expect(demo.createSandbox({ blueprint: "auto", teamId })).rejects.toMatchObject({ code: "team_budget_reached" })
  await demo.setTeamBudget(teamId, { block: false })
  expect((await demo.getPolicy(teamId)).budget).toBeUndefined()
})

it("o custo acompanha o preço, que some das telas ao ser removido", async () => {
  const demo = api()
  const query = { scope: "organization", from: "2026-12-01", to: "2026-12-20", timeZone: "America/Sao_Paulo" } as const
  const report = await demo.getUsage(query)
  const team = await demo.getTeamBudget("team-pagamentos")
  expect(report.teams?.[0].cost).toBe(team.spent)
  expect(await demo.getSandboxCost("s")).toMatchObject({ currency: "BRL" })
  const dollar: UsagePrice = { currency: "USD", cpuHour: 1, gbHour: 0, timeZone: "UTC" }
  await expect(demo.setUsagePrice(dollar, false)).rejects.toMatchObject({ code: "currency_change" })
  await demo.setUsagePrice(dollar, true)
  expect((await demo.getUsage(query)).currency).toBe("USD")
  await demo.deleteUsagePrice()
  expect((await demo.getUsage(query)).totals.cost).toBeUndefined()
  expect(await demo.getSandboxCost("s")).toEqual({})
  await demo.deleteTeamBudget("team-pagamentos")
  await demo.setTeamBudget("team-catalogo", { amount: 5 })
  expect((await demo.getBudgets()).teams.map((t) => t.amount !== undefined)).toEqual([false, true, true])
  expect(await demo.getTeamBudget("team-pagamentos")).toMatchObject({ running: 5, on: 3 })
  expect(await demo.getTeamBudget("team-plataforma")).toMatchObject({ block: true })
  await expect(demo.getTeamBudget("outro")).rejects.toThrow("Time não encontrado")
  expect(await (await demo.exportUsage(query)).text()).toContain("Pagamentos")
})
