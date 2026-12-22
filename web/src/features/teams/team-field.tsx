import { OptionSelect } from "@/components/option-select"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { useShareTeams } from "./use-teams"

/** O Select mostra o valor vazio como campo por preencher. */
const PERSONAL = "personal"

/** Escolha do time de um recurso novo; quem não tem time não vê o campo. */
export function TeamField({
  id,
  className,
  personal = "Só eu",
  help,
  value,
  onChange,
}: {
  id: string
  className?: string
  /** Quem vê o recurso sem time. */
  personal?: string
  /** O que muda com um time escolhido. */
  help: string
  value: string
  onChange: (teamId: string) => void
}) {
  const teams = useShareTeams()
  if (teams.length === 0) {
    return null
  }
  return (
    <Field className={className}>
      <FieldLabel htmlFor={id}>Quem vê</FieldLabel>
      <OptionSelect
        id={id}
        options={[
          { value: PERSONAL, label: personal },
          ...teams.map((t) => ({ value: t.id, label: `Time ${t.name}` })),
        ]}
        value={value || PERSONAL}
        onChange={(v) => onChange(v === PERSONAL ? "" : v)}
      />
      {value && <FieldDescription>{help}</FieldDescription>}
    </Field>
  )
}
