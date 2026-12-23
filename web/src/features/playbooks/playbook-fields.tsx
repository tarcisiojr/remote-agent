import { OptionSelect, type Option } from "@/components/option-select"
import { Field, FieldLabel } from "@/components/ui/field"
import { Textarea } from "@/components/ui/textarea"
import type { EventSource, Playbook, PlaybookField } from "@/lib/api"
import { EVENT_SOURCES } from "@/lib/playbooks"

const TYPED = "typed"
const SOURCES: Option[] = [
  { value: TYPED, label: "Escrever um valor" },
  ...Object.entries(EVENT_SOURCES).map(([value, label]) => ({ value, label: `Usar o ${label}` })),
]

/** Os campos de um playbook. Num gatilho, um campo de texto também pode vir do evento. */
export function PlaybookFields({
  id,
  playbook,
  values,
  onValue,
  event,
  onEvent,
}: {
  id: string
  playbook: Playbook
  values: Record<string, string>
  onValue: (key: string, value: string) => void
  event?: Record<string, EventSource>
  onEvent?: (key: string, from: EventSource | null) => void
}) {
  return playbook.fields.map((f) => {
    const fieldId = `${id}-${f.key}`
    const from = event?.[f.key]
    return (
      <Field key={f.key}>
        <FieldLabel htmlFor={from ? `${fieldId}-from` : fieldId}>
          {f.label}
          {!f.required && <span className="font-normal text-muted-foreground">(opcional)</span>}
        </FieldLabel>
        {onEvent && f.type === "text" && (
          <OptionSelect
            id={`${fieldId}-from`}
            label={`De onde vem: ${f.label}`}
            options={SOURCES}
            value={from ?? TYPED}
            onChange={(v) => onEvent(f.key, v === TYPED ? null : (v as EventSource))}
          />
        )}
        {!from && <ValueInput id={fieldId} field={f} value={values[f.key] ?? ""} onChange={(v) => onValue(f.key, v)} />}
      </Field>
    )
  })
}

function ValueInput({
  id,
  field,
  value,
  onChange,
}: {
  id: string
  field: PlaybookField
  value: string
  onChange: (value: string) => void
}) {
  if (field.type === "choice") {
    const options = (field.options ?? []).map((o) => ({ value: o, label: o }))
    return (
      <OptionSelect
        id={id}
        options={field.required ? options : [{ value: "", label: "Nenhuma" }, ...options]}
        value={value}
        onChange={onChange}
        placeholder="Escolha"
      />
    )
  }
  return (
    <Textarea
      id={id}
      rows={1}
      maxLength={4000}
      required={field.required}
      className="max-h-48 min-h-8 pointer-coarse:min-h-11"
      value={value}
      onChange={(e) => onChange(e.target.value)}
    />
  )
}
