import { useId, useState, type FormEvent } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldError, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { api, type TeamBudget } from "@/lib/api"
import { formatMoney, moneyInput, parseMoney } from "@/lib/money"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { BudgetProgress, IncompleteSpending } from "./budget-progress"

/** Um time na lista: o gasto do mês, a verba e a edição dela no próprio lugar. */
export function TeamBudgetRow({ budget, currency }: { budget: TeamBudget; currency: string }) {
  const { teamName, amount, spent = 0 } = budget
  const [editing, setEditing] = useState(false)
  // Fechado o formulário, o foco volta ao botão que o abriu.
  const [returned, setReturned] = useState(false)
  const close = () => {
    setEditing(false)
    setReturned(true)
  }
  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex min-h-7 items-center justify-between gap-4 pointer-coarse:min-h-11">
        <p className="min-w-0 text-sm font-medium break-words">{teamName}</p>
        {!editing && (
          <Button
            variant="ghost"
            size="sm"
            className="shrink-0 pointer-coarse:h-11"
            aria-label={`${amount === undefined ? "Definir" : "Mudar"} orçamento de ${teamName}`}
            autoFocus={returned}
            onClick={() => setEditing(true)}
          >
            {amount === undefined ? "Definir" : "Mudar"}
          </Button>
        )}
      </div>
      {amount === undefined ? (
        <p className="flex flex-wrap justify-between gap-x-4 text-sm text-muted-foreground tabular-nums">
          <span>Gastou {formatMoney(spent, currency)}</span>
          <span>Sem orçamento</span>
        </p>
      ) : (
        <BudgetProgress spent={spent} amount={amount} currency={currency} />
      )}
      {budget.unknownResources && <IncompleteSpending />}
      {editing && <AmountForm budget={budget} currency={currency} onClose={close} />}
    </li>
  )
}

function AmountForm({ budget, currency, onClose }: { budget: TeamBudget; currency: string; onClose: () => void }) {
  const id = useId()
  const queryClient = useQueryClient()
  const { teamId, teamName, amount } = budget
  const [value, setValue] = useState(amount === undefined ? "" : moneyInput(amount))
  const [invalid, setInvalid] = useState(false)
  const save = useMutation({
    mutationFn: (next: number | null) => api.setTeamBudget(teamId, next),
    onSuccess: async (_, next) => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.budgets })
      toast.success(next === null ? `${teamName} ficou sem orçamento` : `Orçamento de ${teamName} salvo`)
      onClose()
    },
    onError: toastError("O orçamento não foi salvo"),
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    const next = parseMoney(value)
    if (next) save.mutate(next)
    else setInvalid(true)
  }
  return (
    <form className="flex flex-col gap-3 pt-1" onSubmit={submit}>
      <Field className="max-w-60">
        <FieldLabel htmlFor={id}>Orçamento mensal, em {currency}</FieldLabel>
        <Input
          id={id}
          inputMode="decimal"
          autoComplete="off"
          autoFocus
          className="tabular-nums pointer-coarse:h-11"
          aria-invalid={invalid}
          aria-describedby={invalid ? `${id}-error` : undefined}
          value={value}
          onChange={(e) => {
            setValue(e.target.value)
            setInvalid(false)
          }}
        />
        {invalid && (
          <FieldError id={`${id}-error`}>Use um valor maior que zero, até um bilhão, como 1500 ou 99,90.</FieldError>
        )}
      </Field>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={save.isPending}>
          {save.isPending && <Spinner data-icon="inline-start" />}
          Salvar
        </Button>
        <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onClose}>
          Cancelar
        </Button>
        {amount !== undefined && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={save.isPending}
            onClick={() => save.mutate(null)}
          >
            Deixar sem orçamento
          </Button>
        )}
      </div>
    </form>
  )
}
