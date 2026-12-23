import { useState, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type Budgets, type TeamBudget, type UsagePrice } from "@/lib/api"
import { formatPrice, monthName } from "@/lib/money"
import { queryKeys } from "@/lib/query-keys"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"
import { PriceForm, RemovePrice } from "./price-form"
import { TeamBudgetRow } from "./team-budget-row"

/** O preço do recurso reservado e a verba mensal de cada time, para quem administra. */
export function BudgetsBlock() {
  const query = useQuery({ queryKey: queryKeys.budgets, queryFn: () => api.getBudgets() })
  return (
    <SettingsGroupBlock title="Preço e orçamentos">
      {query.isPending && <Skeleton className="h-28 w-full" />}
      {query.isError && (
        <LoadError what="o preço e os orçamentos" error={query.error} onRetry={() => void query.refetch()} />
      )}
      {query.data && <BudgetsContent budgets={query.data} />}
    </SettingsGroupBlock>
  )
}

function BudgetsContent({ budgets: { price, teams } }: { budgets: Budgets }) {
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState(false)
  // Fechado o formulário, o foco volta ao botão que o abriu.
  const [returned, setReturned] = useState(false)
  const close = () => {
    setEditing(false)
    setReturned(true)
  }
  const kept = teams.filter((t) => t.amount !== undefined).length
  const refresh = () =>
    Promise.all(
      [queryKeys.budgets, queryKeys.usageReports].map((queryKey) => queryClient.invalidateQueries({ queryKey }))
    )

  if (editing) {
    return <PriceForm price={price} budgets={kept} onClose={close} onSaved={refresh} />
  }
  const edit = (
    <Button
      variant="outline"
      size="sm"
      className="pointer-coarse:h-11"
      autoFocus={returned}
      onClick={() => setEditing(true)}
    >
      {price ? "Mudar preço" : "Definir preço"}
    </Button>
  )
  if (!price) {
    return (
      <div className="flex flex-col gap-6">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
          <p className="text-muted-foreground">
            Defina um preço por vCPU·h e GB·h para ver o custo.
            {kept > 0 &&
              ` ${kept === 1 ? "O orçamento de 1 time está guardado" : `Os orçamentos de ${kept} times estão guardados`}.`}
          </p>
          {edit}
        </div>
        {teams.length > 0 && (
          <TeamList title="Limite de ligadas por time" teams={teams}>
            {RUNNING_HELP}
          </TeamList>
        )}
      </div>
    )
  }
  const month = teams[0]?.month
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 text-sm">
        <PriceText price={price} />
        <div className="flex gap-2">
          {edit}
          <RemovePrice onRemoved={refresh} />
        </div>
      </div>
      {month !== undefined && (
        <TeamList title={`Orçamentos de ${monthName(month)}`} teams={teams} currency={price.currency}>
          O valor vale para cada mês. Em 80% do orçamento, avisamos os maintainers do time ou, se não há nenhum, a
          administração. Em 100%, avisamos os maintainers e a administração. Nada do que está ligado é interrompido.
          Sandboxes sem time não entram em nenhum orçamento. {RUNNING_HELP}
        </TeamList>
      )}
    </div>
  )
}

const RUNNING_HELP = "O limite de ligadas vale ao criar e ao retomar, e soma as sandboxes de todas as pessoas no time."

function TeamList({
  title,
  teams,
  currency,
  children,
}: {
  title: string
  teams: TeamBudget[]
  currency?: string
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-3">
      <h4 className="text-sm font-medium">{title}</h4>
      <ul aria-label={title} className="divide-y divide-border border-y border-border">
        {teams.map((t) => (
          <TeamBudgetRow key={t.teamId} budget={t} currency={currency} />
        ))}
      </ul>
      <p className="max-w-[65ch] text-sm text-muted-foreground">{children}</p>
    </div>
  )
}

function PriceText({ price }: { price: UsagePrice }) {
  return (
    <div className="flex flex-col gap-0.5">
      <p className="tabular-nums">
        {formatPrice(price.cpuHour)} por vCPU·h e {formatPrice(price.gbHour)} por GB·h, em {price.currency}
      </p>
      <p className="text-muted-foreground">O mês começa no fuso {price.timeZone}.</p>
    </div>
  )
}
