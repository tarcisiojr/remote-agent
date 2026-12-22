import { OptionSelect } from "@/components/option-select"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import type { AccountChoice } from "./use-connections"

/** Por que o repositório não pode ser usado, com quem pode mudar isso. */
export function RepoBlocked({ reason }: { reason: string }) {
  return reason ? <FieldError className="first-letter:uppercase">{reason}.</FieldError> : null
}

/**
 * Conta de código de um repositório. Só aparece quando há o que decidir: com
 * uma conta só, a plataforma usa ela e não pergunta nada.
 */
export function AccountField({ id, choice }: { id: string; choice: AccountChoice }) {
  const { candidates, selected, gone, undecided, pick } = choice
  if (candidates.length === 0 || (candidates.length === 1 && !gone)) {
    return null
  }
  return (
    <Field>
      <FieldLabel htmlFor={id}>Conta de código</FieldLabel>
      <OptionSelect
        id={id}
        options={candidates.map((c) => ({ value: c.id, label: c.name }))}
        value={selected}
        onChange={pick}
        placeholder="Escolha a conta"
      />
      <FieldDescription>
        {gone
          ? "A conta que era usada foi apagada. Escolha com qual o agente continua."
          : undecided
            ? "Mais de uma conta serve a este repositório. Escolha com qual o agente trabalha."
            : "O agente clona, envia branches e abre MRs ou PRs com ela."}
      </FieldDescription>
    </Field>
  )
}
