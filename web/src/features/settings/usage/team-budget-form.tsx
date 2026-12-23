import { useId, useState, type FormEvent } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { api, type TeamBudget, type TeamBudgetChange } from "@/lib/api"
import { budgetReturns, moneyInput, parseMoney } from "@/lib/money"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

const MAX_RUNNING = 10_000

/** O número digitado; zero para vazio, que é sem limite, e undefined se não serve. */
function parseRunning(text: string): number | undefined {
  const typed = text.trim()
  const value = /^\d{0,5}$/.test(typed) ? Number(typed) : MAX_RUNNING + 1
  return value > MAX_RUNNING || (typed !== "" && value === 0) ? undefined : value
}

/** A verba, se ela impede e o limite de ligadas de um time. Sem preço (`currency`), só o limite. */
export function TeamBudgetForm({
  budget,
  currency,
  onClose,
}: {
  budget: TeamBudget
  currency?: string
  onClose: () => void
}) {
  const id = useId()
  const queryClient = useQueryClient()
  const { teamId, teamName, spent = 0, on, month } = budget
  // O que o formulário abriu: salvar manda só o que mudou, e não desfaz o que outra pessoa gravou.
  const [before] = useState({
    amount: budget.amount === undefined ? "" : moneyInput(budget.amount),
    block: budget.block ?? false,
    running: budget.running ?? 0,
  })
  const [amount, setAmount] = useState(before.amount)
  const [block, setBlock] = useState(before.block)
  const [running, setRunning] = useState(before.running ? String(before.running) : "")
  const [invalid, setInvalid] = useState<"amount" | "running" | null>(null)

  const save = useMutation({
    mutationFn: (change: TeamBudgetChange | null) =>
      change ? api.setTeamBudget(teamId, change) : api.deleteTeamBudget(teamId),
    onSuccess: async (_, change) => {
      // O aviso de quem vai criar uma sandbox vem da política.
      await Promise.all(
        [queryKeys.budgets, queryKeys.policy].map((queryKey) => queryClient.invalidateQueries({ queryKey }))
      )
      toast.success(change ? `${teamName}: mudanças salvas` : `${teamName} ficou sem orçamento`)
      onClose()
    },
    onError: toastError("As mudanças não foram salvas"),
  })

  const nextAmount = amount.trim() === "" ? undefined : parseMoney(amount)
  const nextRunning = parseRunning(running)
  const submit = (e: FormEvent) => {
    e.preventDefault()
    // Vazio num time que tem orçamento não o tira: para isso há um botão.
    if (currency !== undefined && !nextAmount && (amount.trim() !== "" || budget.amount !== undefined || block)) {
      setInvalid("amount")
    } else if (nextRunning === undefined) {
      setInvalid("running")
    } else {
      const change: TeamBudgetChange = {
        ...(currency !== undefined && nextAmount && amount !== before.amount && { amount: nextAmount }),
        ...(currency !== undefined && block !== before.block && { block }),
        ...(nextRunning !== before.running && { running: nextRunning }),
      }
      if (Object.keys(change).length === 0) onClose()
      else save.mutate(change)
    }
  }
  const reached = block && !!nextAmount && spent >= nextAmount && month !== undefined
  const crowded = !!nextRunning && on > nextRunning

  return (
    <form className="flex flex-col gap-4 pt-1" onSubmit={submit}>
      {currency !== undefined && (
        <>
          <Field className="max-w-60">
            <FieldLabel htmlFor={`${id}-amount`}>Orçamento mensal, em {currency}</FieldLabel>
            <Input
              id={`${id}-amount`}
              inputMode="decimal"
              autoComplete="off"
              autoFocus
              className="tabular-nums pointer-coarse:h-11"
              aria-invalid={invalid === "amount"}
              aria-describedby={invalid === "amount" ? `${id}-amount-error` : undefined}
              value={amount}
              onChange={(e) => {
                setAmount(e.target.value)
                setInvalid(null)
              }}
            />
            {invalid === "amount" && (
              <FieldError id={`${id}-amount-error`}>
                Use um valor maior que zero, até um bilhão, como 1500 ou 99,90.
              </FieldError>
            )}
          </Field>
          <Field orientation="horizontal" className="max-w-[65ch]">
            <Checkbox
              id={`${id}-block`}
              checked={block}
              onCheckedChange={(checked) => {
                setBlock(checked)
                setInvalid(null)
              }}
              aria-describedby={`${id}-block-help`}
            />
            <FieldContent>
              <FieldLabel htmlFor={`${id}-block`}>Impedir novas sandboxes ao atingir o orçamento</FieldLabel>
              <FieldDescription id={`${id}-block-help`}>
                O que está ligado continua, e as pessoas ainda retomam as suas. Tarefas novas esperam.
              </FieldDescription>
              {reached && (
                <p role="status" className="text-sm text-pretty">
                  O time já gastou este valor: ao salvar, novas sandboxes esperam até {budgetReturns(month)}.
                </p>
              )}
            </FieldContent>
          </Field>
        </>
      )}
      <Field className="max-w-[65ch]">
        <FieldLabel htmlFor={`${id}-running`}>Limite de sandboxes ligadas</FieldLabel>
        <Input
          id={`${id}-running`}
          inputMode="numeric"
          autoComplete="off"
          autoFocus={currency === undefined}
          className="max-w-60 tabular-nums pointer-coarse:h-11"
          aria-invalid={invalid === "running"}
          aria-describedby={invalid === "running" ? `${id}-running-error` : `${id}-running-help`}
          value={running}
          onChange={(e) => {
            setRunning(e.target.value)
            setInvalid(null)
          }}
        />
        {invalid === "running" ? (
          <FieldError id={`${id}-running-error`}>Use um número de 1 a 10.000, ou deixe vazio.</FieldError>
        ) : (
          <FieldDescription id={`${id}-running-help`}>Vazio, sem limite.</FieldDescription>
        )}
        {crowded && (
          <p role="status" className="text-sm text-pretty">
            O time tem {on} sandboxes ligadas agora. Nenhuma é desligada; as novas esperam uma vaga.
          </p>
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
        {currency !== undefined && budget.amount !== undefined && (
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
