import { OptionSelect } from "@/components/option-select"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import type { AccountChoice } from "./use-connections"

/** Por que o repositório não pode ser usado, com quem pode mudar isso. */
export function RepoBlocked({ reason }: { reason: string }) {
  return reason ? <FieldError className="first-letter:uppercase">{reason}.</FieldError> : null
}

/**
 * Conta de código de um repositório. Com uma conta só, a plataforma usa ela e não
 * pergunta nada; se há uma do time, aparece sempre, para a pessoa saber com que
 * nome o agente trabalha.
 */
export function AccountField({
  id,
  choice,
  credit = "O MR ou PR diz que foi a seu pedido.",
}: {
  id: string
  choice: AccountChoice
  /** O que o MR ou PR diz de quem está por trás da conta do time. */
  credit?: string
}) {
  const { candidates, selected, gone, undecided, pick, robot } = choice
  const ofTeam = candidates.some((c) => c.teamId)
  if (candidates.length === 0 || (candidates.length === 1 && !gone && !ofTeam)) {
    return null
  }
  return (
    <Field>
      <FieldLabel htmlFor={id}>Conta de código</FieldLabel>
      <OptionSelect
        id={id}
        options={candidates.map((c) => ({
          value: c.id,
          label: c.name,
          group: ofTeam ? (c.teamId ? "Do time" : "Suas contas") : undefined,
        }))}
        value={selected}
        onChange={pick}
        placeholder="Escolha a conta"
      />
      <FieldDescription>
        {gone && !selected
          ? "A conta que era usada não está mais disponível. Escolha com qual o agente continua."
          : undecided
            ? "Mais de uma conta serve a este repositório. Escolha com qual o agente trabalha."
            : robot
              ? `O agente trabalha como @${robot.username}. ${credit}`
              : "O agente clona, envia branches e abre MRs ou PRs com ela."}
      </FieldDescription>
    </Field>
  )
}
