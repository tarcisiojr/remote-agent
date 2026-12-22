import { dayIn } from "../usage"
import { demoUsageReport, withCost } from "./demo-usage"
import { ApiError, type PlatformApi, type TeamBudget, type UsagePrice } from "./types"

type BudgetApi = Pick<
  PlatformApi,
  | "getUsage"
  | "exportUsage"
  | "getBudgets"
  | "setUsagePrice"
  | "deleteUsagePrice"
  | "getTeamBudget"
  | "setTeamBudget"
  | "getSandboxCost"
>

const UNIT = 1_000_000

/** O uso, o preço e os orçamentos da demonstração, em memória: um time perto da verba, um que passou e um sem. */
export function demoBudgets(now: () => number): BudgetApi {
  let price: UsagePrice | undefined = {
    currency: "BRL",
    cpuHour: 0.1 * UNIT,
    gbHour: 0.025 * UNIT,
    timeZone: "America/Sao_Paulo",
  }
  const month = () => {
    const today = dayIn(price?.timeZone ?? "UTC", new Date(now()))
    const query = { from: `${today.slice(0, 8)}01`, to: today, timeZone: price?.timeZone ?? "UTC" }
    return withCost(demoUsageReport({ ...query, scope: "organization" }, now()), price)
  }
  const amounts = new Map<string, number>()
  for (const t of month().teams ?? []) {
    const share = { "team-pagamentos": 0.825, "team-plataforma": 1.045 }[t.teamId ?? ""]
    if (share) amounts.set(t.teamId ?? "", Math.max(UNIT, Math.round((t.cost ?? 0) / share / UNIT) * UNIT))
  }
  const budgets = (): TeamBudget[] => {
    const report = month()
    return (report.teams ?? []).flatMap((t) =>
      t.teamId
        ? {
            teamId: t.teamId,
            teamName: t.name ?? "",
            amount: amounts.get(t.teamId),
            ...(price && { month: report.from.slice(0, 7), currency: price.currency, spent: t.cost }),
          }
        : []
    )
  }
  return {
    async getUsage(query) {
      return withCost(demoUsageReport(query, now()), price)
    },
    async exportUsage(query) {
      const { totals, teams = [{ ...totals, name: "Meu uso" }] } = demoUsageReport(query, now())
      const rows = teams.map((t) => [t.name ?? "Sem time", t.runSeconds / 3600, t.cpuSeconds / 3600].join(","))
      return new Blob([["grupo,horas_ligada,vcpu_horas", ...rows].join("\n")], { type: "text/csv" })
    },
    async getBudgets() {
      return { price, teams: budgets() }
    },
    async setUsagePrice(next, confirmCurrency) {
      if (next.currency !== price?.currency && amounts.size > 0 && !confirmCurrency) {
        throw new ApiError(409, "currency_change", "confirme a troca da moeda")
      }
      price = { ...next }
    },
    async deleteUsagePrice() {
      price = undefined
    },
    async getTeamBudget(teamId) {
      const budget = budgets().find((b) => b.teamId === teamId)
      if (!budget) {
        throw new ApiError(404, "not_found", "Time não encontrado.")
      }
      return budget
    },
    async setTeamBudget(teamId, amount) {
      if (amount === null) amounts.delete(teamId)
      else amounts.set(teamId, amount)
    },
    async getSandboxCost() {
      return price ? { cost: 21 * 2 * (price.cpuHour + 2 * price.gbHour), currency: price.currency } : {}
    },
  }
}
