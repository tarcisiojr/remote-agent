import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { FREQUENCIES, toCron, WEEK_DAYS, type Frequency, type Recurrence } from "./schedule"

/** Os campos de uma periodicidade, para ficar dentro de uma grade de duas colunas. */
export function RecurrenceFields({
  id,
  value,
  frequencies = FREQUENCIES,
  onChange,
}: {
  /** Começo dos ids dos campos. */
  id: string
  value: Recurrence
  frequencies?: typeof FREQUENCIES
  onChange: (value: Recurrence) => void
}) {
  const { frequency } = value
  return (
    <>
      <Choice
        id={`${id}-frequency`}
        label="Quando"
        items={frequencies}
        value={frequency}
        onChange={(v) => onChange({ ...value, frequency: v as Frequency, cron: value.cron || toCron(value) })}
      />
      {frequency === "weekly" && (
        <Choice
          id={`${id}-day`}
          label="Dia"
          items={WEEK_DAYS}
          value={value.day}
          onChange={(day) => onChange({ ...value, day })}
        />
      )}
      {frequency === "custom" && (
        <Field>
          <FieldLabel htmlFor={`${id}-cron`}>Expressão cron</FieldLabel>
          <Input
            id={`${id}-cron`}
            className="font-mono"
            placeholder="0 9 1 * *"
            autoCapitalize="none"
            spellCheck={false}
            value={value.cron}
            onChange={(e) => onChange({ ...value, cron: e.target.value })}
          />
        </Field>
      )}
      {["daily", "weekdays", "weekly"].includes(frequency) && (
        <Field>
          <FieldLabel htmlFor={`${id}-time`}>Horário</FieldLabel>
          <Input
            id={`${id}-time`}
            type="time"
            required
            value={value.time}
            onChange={(e) => onChange({ ...value, time: e.target.value })}
          />
        </Field>
      )}
    </>
  )
}

export function Choice({
  id,
  label,
  items,
  value,
  onChange,
}: {
  id: string
  label: string
  items: readonly { value: string; label: string }[]
  value: string
  onChange: (value: string) => void
}) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Select items={[...items]} value={value} onValueChange={(v) => v && onChange(v)}>
        <SelectTrigger id={id} className="w-full pointer-coarse:h-11">
          <SelectValue placeholder="Escolha" />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {items.map((i) => (
              <SelectItem key={i.value} value={i.value}>
                {i.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    </Field>
  )
}
