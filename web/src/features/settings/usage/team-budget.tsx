import { useQuery } from "@tanstack/react-query"

import { api } from "@/lib/api"
import { budgetReturns, formatMoney, monthName } from "@/lib/money"
import { queryKeys } from "@/lib/query-keys"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"
import { BudgetProgress, IncompleteSpending, RunningCount } from "./budget-progress"

/** O orçamento do mês e o limite de ligadas de um time, para quem vê o uso dele. Sem nenhum, nada aparece. */
export function TeamBudgetSummary({ teamId }: { teamId: string }) {
  const query = useQuery({ queryKey: queryKeys.teamBudget(teamId), queryFn: () => api.getTeamBudget(teamId) })
  if (query.isError) {
    return <LoadError what="o orçamento do time" error={query.error} onRetry={() => void query.refetch()} />
  }
  const { amount, spent, currency, month, block, running, on = 0 } = query.data ?? {}
  const limit = running !== undefined && <RunningCount on={on} running={running} />
  if (amount === undefined || spent === undefined || currency === undefined || month === undefined) {
    return limit && <SettingsGroupBlock title="Limite do time">{limit}</SettingsGroupBlock>
  }
  return (
    <SettingsGroupBlock title={`Orçamento de ${monthName(month)}`}>
      <div className="flex max-w-xl flex-col gap-3">
        <BudgetProgress spent={spent} amount={amount} currency={currency} />
        {query.data?.unknownResources && <IncompleteSpending />}
        <p className="text-sm text-pretty text-muted-foreground">
          {spent < amount
            ? `Faltam ${formatMoney(amount - spent, currency)} para atingir.`
            : `Passou ${formatMoney(spent - amount, currency)} do valor.`}{" "}
          {block
            ? `${spent < amount ? "Ao atingir, novas" : "Novas"} sandboxes esperam até ${budgetReturns(month)}; o que está ligado continua, e dá para retomar.`
            : "Nada é interrompido ao atingir."}{" "}
          Quem administra a plataforma muda o valor.
        </p>
        {limit}
      </div>
    </SettingsGroupBlock>
  )
}
