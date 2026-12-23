import type { TaskFix, TriggerFix } from "@/lib/api"

/** "off", ou quantas vezes o agente tenta em cada MR ou PR. */
export type FixChoice = "off" | "1" | "2" | "3" | "4" | "5"

const tries = (n: number) => (n === 1 ? "1 tentativa" : `${n} tentativas`)

export const FIX_OPTIONS: readonly { value: FixChoice; label: string }[] = [
  { value: "off", label: "Não corrigir" },
  ...(["1", "2", "3", "4", "5"] as const).map((value) => ({ value, label: `Até ${tries(Number(value))}` })),
]

export const fixChoice = (fix?: TriggerFix | null): FixChoice => (fix ? (String(fix.attempts) as FixChoice) : "off")

export const fixOf = (choice: FixChoice): TriggerFix | undefined =>
  choice === "off" ? undefined : { attempts: Number(choice) }

export const fixSummary = (fix?: TriggerFix | null) =>
  fix ? `Corrige o CI, até ${tries(fix.attempts)}` : "Não corrige o CI"

/** Como a pessoa chama a mudança, pelo endereço dela. */
export const changeName = ({ number, url = "" }: TaskFix) =>
  url.includes("/merge_requests/") ? `MR !${number}` : url.includes("/pull/") ? `PR #${number}` : `MR ou PR ${number}`

const FIX_STATES: Record<TaskFix["state"], string> = {
  watching: "acompanhando o CI",
  sending: "levando a falha ao agente",
  working: "o agente recebeu a falha",
  stopped: "a correção parou",
  done: "encerrado",
}

/** O estado e a tentativa atual. */
export function fixState({ state, attempts, limit = attempts }: TaskFix): string {
  return attempts > 0
    ? `${FIX_STATES[state]}, tentativa ${attempts} de ${Math.max(limit, attempts)}`
    : FIX_STATES[state]
}
