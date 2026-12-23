import { useId, useState, type FormEvent } from "react"
import { useMutation } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { api, ApiError, type UsagePrice } from "@/lib/api"
import { moneyInput, parseMoney } from "@/lib/money"
import { toastError } from "@/lib/toast-error"
import { browserTimeZone } from "@/lib/usage"
import { ConfirmDeleteButton, ConfirmDialog } from "../confirm-delete-button"

const INVALID = "Use um valor de zero a um bilhão, como 0,10."

/** O preço da organização. Trocar a moeda com orçamentos definidos pede confirmação. */
export function PriceForm({
  price,
  budgets,
  onClose,
  onSaved,
}: {
  price?: UsagePrice
  /** Quantos times têm orçamento. */
  budgets: number
  onClose: () => void
  onSaved: () => Promise<unknown>
}) {
  const id = useId()
  const [currency, setCurrency] = useState(price?.currency ?? "")
  const [cpu, setCpu] = useState(price ? moneyInput(price.cpuHour) : "")
  const [gb, setGb] = useState(price ? moneyInput(price.gbHour) : "")
  const [timeZone, setTimeZone] = useState(price?.timeZone ?? browserTimeZone())
  const [tried, setTried] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const cpuHour = parseMoney(cpu || "0")
  const gbHour = parseMoney(gb || "0")
  const free = cpuHour === 0 && gbHour === 0
  const save = useMutation({
    mutationFn: ({ next, confirmed }: { next: UsagePrice; confirmed: boolean }) => api.setUsagePrice(next, confirmed),
    onSuccess: async () => {
      await onSaved()
      toast.success("Preço salvo")
      onClose()
    },
    onError: (error) => {
      if (error instanceof ApiError && error.code === "currency_change") setConfirming(true)
      else toastError("O preço não foi salvo")(error)
    },
  })
  const send = (confirmed: boolean) => {
    if (cpuHour === undefined || gbHour === undefined || free) return
    save.mutate({ next: { currency: currency.trim(), cpuHour, gbHour, timeZone: timeZone.trim() }, confirmed })
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setTried(true)
    send(false)
  }
  return (
    <form className="max-w-xl" onSubmit={submit}>
      <FieldGroup>
        <Field className="max-w-48">
          <FieldLabel htmlFor={`${id}-currency`}>Moeda</FieldLabel>
          <Input
            id={`${id}-currency`}
            className="pointer-coarse:h-11"
            autoFocus
            required
            maxLength={12}
            aria-describedby={`${id}-currency-help`}
            value={currency}
            onChange={(e) => setCurrency(e.target.value)}
          />
          <FieldDescription id={`${id}-currency-help`}>Como aparece nas telas: BRL, USD, créditos.</FieldDescription>
        </Field>
        <div className="flex flex-wrap gap-4">
          <MoneyField
            id={`${id}-cpu`}
            label="Preço da vCPU·h"
            value={cpu}
            onChange={setCpu}
            invalid={tried && cpuHour === undefined}
          />
          <MoneyField
            id={`${id}-gb`}
            label="Preço do GB·h"
            value={gb}
            onChange={setGb}
            invalid={tried && gbHour === undefined}
          />
          {tried && (cpuHour === undefined || gbHour === undefined) && (
            <FieldError className="w-full">{INVALID}</FieldError>
          )}
          {tried && free && (
            <FieldError className="w-full">
              Dê um preço à vCPU·h ou ao GB·h. Para não ter custo, remova o preço.
            </FieldError>
          )}
          <FieldDescription className="w-full">
            Vale para toda a organização, inclusive para o que já foi usado.
          </FieldDescription>
        </div>
        <Field className="max-w-72">
          <FieldLabel htmlFor={`${id}-zone`}>Fuso</FieldLabel>
          <Input
            id={`${id}-zone`}
            className="pointer-coarse:h-11"
            required
            list={`${id}-zones`}
            autoComplete="off"
            spellCheck={false}
            aria-describedby={`${id}-zone-help`}
            value={timeZone}
            onChange={(e) => setTimeZone(e.target.value)}
          />
          <datalist id={`${id}-zones`}>
            {["UTC", ...Intl.supportedValuesOf("timeZone")].map((zone) => (
              <option key={zone} value={zone} />
            ))}
          </datalist>
          <FieldDescription id={`${id}-zone-help`}>Define quando o mês começa.</FieldDescription>
        </Field>
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={save.isPending}>
            {save.isPending && <Spinner data-icon="inline-start" />}
            Salvar preço
          </Button>
          <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onClose}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={`Trocar a moeda para ${currency.trim()}?`}
        description={currencyChange(budgets, price?.currency, currency.trim())}
        confirmLabel="Trocar a moeda"
        onConfirm={() => send(true)}
      />
    </form>
  )
}

function currencyChange(budgets: number, from: string | undefined, to: string): string {
  const have = budgets === 1 ? "1 time tem" : `${budgets} times têm`
  return `${have} orçamento ${from ? `em ${from}` : "guardado"}. Os valores ficam iguais e passam a valer em ${to}.`
}

/** Um valor em dinheiro, digitado com vírgula. */
function MoneyField({
  id,
  label,
  value,
  onChange,
  invalid,
}: {
  id: string
  label: string
  value: string
  onChange: (value: string) => void
  invalid: boolean
}) {
  return (
    <Field className="w-36">
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        inputMode="decimal"
        autoComplete="off"
        placeholder="0,00"
        className="tabular-nums pointer-coarse:h-11"
        aria-invalid={invalid}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
    </Field>
  )
}

export function RemovePrice({ onRemoved }: { onRemoved: () => Promise<unknown> }) {
  const remove = useMutation({
    mutationFn: () => api.deleteUsagePrice(),
    onSuccess: async () => {
      await onRemoved()
      toast.success("Preço removido")
    },
    onError: toastError("O preço não foi removido"),
  })
  return (
    <ConfirmDeleteButton
      label="Remover preço"
      text="Remover"
      icon={null}
      className=""
      disabled={remove.isPending}
      title="Remover o preço?"
      description="O custo some das telas, os avisos param e nenhum orçamento impede novas sandboxes. Os orçamentos ficam guardados."
      confirmLabel="Remover preço"
      onConfirm={() => remove.mutate()}
    />
  )
}
