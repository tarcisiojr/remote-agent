import { useState } from "react"

import { Button } from "@/components/ui/button"
import type { TeamBudget } from "@/lib/api"
import { budgetReturns, formatMoney } from "@/lib/money"
import { BudgetProgress, IncompleteSpending, RunningCount } from "./budget-progress"
import { TeamBudgetForm } from "./team-budget-form"

/** Um time na lista: o gasto do mês, a verba, o limite de ligadas e a edição deles no próprio lugar. */
export function TeamBudgetRow({ budget, currency }: { budget: TeamBudget; currency?: string }) {
  const { teamName, amount, spent = 0, block, running, on, month } = budget
  const [editing, setEditing] = useState(false)
  // Fechado o formulário, o foco volta ao botão que o abriu.
  const [returned, setReturned] = useState(false)
  const close = () => {
    setEditing(false)
    setReturned(true)
  }
  const label = (currency === undefined || amount === undefined) && running === undefined ? "Definir" : "Mudar"
  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex min-h-7 items-center justify-between gap-4 pointer-coarse:min-h-11">
        <p className="min-w-0 text-sm font-medium break-words">{teamName}</p>
        {!editing && (
          <Button
            variant="ghost"
            size="sm"
            className="shrink-0 pointer-coarse:h-11"
            aria-label={`${label} ${currency === undefined ? "limite" : "orçamento e limite"} de ${teamName}`}
            autoFocus={returned}
            onClick={() => setEditing(true)}
          >
            {label}
          </Button>
        )}
      </div>
      {currency !== undefined &&
        (amount === undefined ? (
          <p className="flex flex-wrap justify-between gap-x-4 text-sm text-muted-foreground tabular-nums">
            <span>Gastou {formatMoney(spent, currency)}</span>
            <span>Sem orçamento</span>
          </p>
        ) : (
          <BudgetProgress spent={spent} amount={amount} currency={currency} />
        ))}
      {currency !== undefined && budget.unknownResources && <IncompleteSpending />}
      <div className="flex flex-wrap justify-between gap-x-4 gap-y-0.5 text-sm text-muted-foreground">
        <RunningCount on={on} running={running} />
        {currency !== undefined && block && amount !== undefined && month !== undefined && (
          <p>
            {spent < amount
              ? "Impede novas sandboxes ao atingir"
              : `Novas sandboxes esperam até ${budgetReturns(month)}`}
          </p>
        )}
      </div>
      {editing && <TeamBudgetForm budget={budget} currency={currency} onClose={close} />}
    </li>
  )
}
