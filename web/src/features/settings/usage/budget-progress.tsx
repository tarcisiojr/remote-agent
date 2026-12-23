import { OctagonAlertIcon, TriangleAlertIcon } from "lucide-react"

import { budgetPercent, formatAmount, formatMoney } from "@/lib/money"

const NEAR = 80

/** O gasto do mês contra o orçamento: a barra, os dois valores e o estado por escrito. */
export function BudgetProgress({ spent, amount, currency }: { spent: number; amount: number; currency: string }) {
  const percent = budgetPercent(spent, amount)
  return (
    <div className="flex flex-col gap-1.5">
      <div aria-hidden className="h-2 overflow-hidden rounded-sm bg-muted">
        {spent > 0 && (
          <div className="h-full min-w-0.5 rounded-r-sm bg-chart-5" style={{ width: `${Math.min(percent, 100)}%` }} />
        )}
      </div>
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-0.5 text-sm tabular-nums">
        <p>
          {formatAmount(spent)} de {formatMoney(amount, currency)}
        </p>
        <p className="flex items-center gap-1.5">
          {percent >= 100 && <OctagonAlertIcon aria-hidden className="size-4 shrink-0 text-destructive" />}
          {percent >= NEAR && percent < 100 && (
            <TriangleAlertIcon aria-hidden className="size-4 shrink-0 text-warning" />
          )}
          {percent >= 100 ? `Orçamento atingido: ${percent}%` : `${percent}% usado`}
        </p>
      </div>
    </div>
  )
}

/** A ressalva de um gasto que não conta tudo. */
export function IncompleteSpending() {
  return (
    <p className="text-sm text-pretty text-muted-foreground">
      O gasto real é maior: parte do tempo não tem os recursos registrados.
    </p>
  )
}

/** Quantas o time tem ligadas, contra o limite dele. */
export function RunningCount({ on, running }: { on: number; running?: number }) {
  const full = running !== undefined && on >= running
  return (
    <p className="flex items-center gap-1.5 text-sm tabular-nums">
      {full && <TriangleAlertIcon aria-hidden className="size-4 shrink-0 text-warning" />}
      {running === undefined
        ? `${on} ${on === 1 ? "ligada" : "ligadas"}, sem limite`
        : `${on} de ${running} ${running === 1 ? "ligada" : "ligadas"}${full ? ": limite atingido" : ""}`}
    </p>
  )
}
