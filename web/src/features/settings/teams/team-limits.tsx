import { useId } from "react"
import { useQuery } from "@tanstack/react-query"

import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field"
import { OptionSelect } from "@/components/option-select"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type LimitedTime, type TeamLimits as Limits } from "@/lib/api"
import { formatDuration } from "@/lib/duration"
import { sizeLabel } from "@/lib/lifecycle"
import { queryKeys } from "@/lib/query-keys"
import {
  ACCESS_PRESETS,
  DONE_KEEP_PRESETS,
  DONE_SUSPEND_PRESETS,
  IDLE_PRESETS,
  KEEP_ON_PRESETS,
  KEEP_SUSPENDED_PRESETS,
  PRINT_PRESETS,
} from "../limits"
import { LoadError } from "../load-error"

const INHERIT = "inherit"

const TIMES: { key: LimitedTime; label: string; presets: number[]; zero: string }[] = [
  { key: "idleSuspend", label: "Suspender quando ficar inativa", presets: IDLE_PRESETS, zero: "nunca" },
  { key: "keepOnMax", label: "Manter ligada sem uso, no máximo", presets: KEEP_ON_PRESETS, zero: "não permitir" },
  { key: "keepSuspended", label: "Apagar a suspensa após", presets: KEEP_SUSPENDED_PRESETS, zero: "nunca" },
  { key: "doneSuspend", label: "Suspender a de tarefa concluída após", presets: DONE_SUSPEND_PRESETS, zero: "nunca" },
  { key: "doneKeep", label: "Apagar a de tarefa concluída após", presets: DONE_KEEP_PRESETS, zero: "nunca" },
  { key: "printKeep", label: "Guardar os prints do navegador por", presets: PRINT_PRESETS, zero: "nunca" },
  { key: "agentTokenTTL", label: "Validade do acesso à plataforma", presets: ACCESS_PRESETS, zero: "nunca" },
]

/** Se um tempo do time aperta o da organização. O zero proíbe em keepOnMax, e nos outros é "nunca". */
function tightens(key: LimitedTime, value: number, org: number): boolean {
  if (key === "keepOnMax") {
    return value < org
  }
  return value !== 0 && (org === 0 || value < org)
}

/** Os tempos e tamanhos que o time aperta. Cada escolha é salva na hora. */
export function TeamLimits({
  limits = {},
  disabled,
  onChange,
}: {
  limits?: Limits
  disabled: boolean
  onChange: (limits: Limits) => void
}) {
  const id = useId()
  // A dos recursos pessoais é a da organização, sem time nenhum.
  const policy = useQuery({ queryKey: queryKeys.policyOf(""), queryFn: () => api.getPolicy() })
  if (policy.isError) {
    return <LoadError what="os tempos da organização" error={policy.error} onRetry={() => void policy.refetch()} />
  }
  if (!policy.data) {
    return <Skeleton className="h-40 w-full max-w-md" />
  }
  const org = policy.data
  const sizes = org.sizes.value
  const chosen = limits.sizes?.length ? sizes.filter((s) => limits.sizes?.includes(s.name)) : sizes
  return (
    <FieldSet className="max-w-xl">
      <FieldLegend variant="label">Tempos e tamanhos</FieldLegend>
      <FieldDescription>
        Valem para as sandboxes deste time. O time encurta os tempos e reduz os tamanhos da organização; não amplia.
      </FieldDescription>
      <FieldGroup className="gap-4">
        {TIMES.map(({ key, label, presets, zero }) => {
          const text = (s: number) => (s === 0 ? zero : formatDuration(s))
          const value = limits[key]
          const fits = presets.filter((s) => tightens(key, s, org[key].value))
          const values = value === undefined || fits.includes(value) ? fits : [...fits, value].sort((a, b) => a - b)
          const ignored = value !== undefined && !tightens(key, value, org[key].value)
          return (
            <Field key={key}>
              <FieldLabel htmlFor={`${id}-${key}`}>{label}</FieldLabel>
              <div className="max-w-64">
                <OptionSelect
                  id={`${id}-${key}`}
                  disabled={disabled}
                  options={[
                    { value: INHERIT, label: `Da organização (${text(org[key].value)})` },
                    ...values.map((s) => ({ value: String(s), label: s === 0 ? "Não permitir" : text(s) })),
                  ]}
                  value={value === undefined ? INHERIT : String(value)}
                  onChange={(v) => onChange({ ...limits, [key]: v === INHERIT ? undefined : Number(v) })}
                />
              </div>
              {ignored && (
                <FieldDescription>Não tem efeito hoje: a organização já usa {text(org[key].value)}.</FieldDescription>
              )}
            </Field>
          )
        })}
        {sizes.length > 1 && (
          <FieldSet className="gap-2">
            <FieldLegend variant="label">Tamanhos permitidos</FieldLegend>
            {sizes.map((size) => {
              const checked = chosen.includes(size)
              return (
                <Field key={size.name} orientation="horizontal" className="pointer-coarse:min-h-11">
                  <Checkbox
                    id={`${id}-size-${size.name}`}
                    checked={checked}
                    // Sem nenhum tamanho não haveria sandbox: o último fica.
                    disabled={disabled || (checked && chosen.length === 1)}
                    onCheckedChange={(on) => {
                      const next = sizes.filter((s) => (s === size ? on : chosen.includes(s))).map((s) => s.name)
                      onChange({ ...limits, sizes: next.length === sizes.length ? undefined : next })
                    }}
                  />
                  <FieldLabel htmlFor={`${id}-size-${size.name}`} className="font-normal">
                    {sizeLabel(size)}
                  </FieldLabel>
                </Field>
              )
            })}
          </FieldSet>
        )}
      </FieldGroup>
    </FieldSet>
  )
}
