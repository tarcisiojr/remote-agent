import type { OwnVariablesMode, VariableChoice } from "./api/types"

/** Um gatilho novo não leva nenhuma: quem escreve a issue influencia o que o agente faz com elas. */
export const NO_VARIABLES: VariableChoice = { mode: "none" }

export const VARIABLE_CHOICES: readonly { value: OwnVariablesMode; label: string }[] = [
  { value: "none", label: "Nenhuma" },
  { value: "named", label: "Só as que eu escolher" },
  { value: "all", label: "Todas" },
]

/** As de `needed` que a escolha não leva. */
export const leftOut = ({ mode, names = [] }: VariableChoice, needed: string[] = []) =>
  mode === "all" ? [] : needed.filter((n) => mode === "none" || !names.includes(n))

/** Só com nomes marcados a escolha por nome vale. */
export const validChoice = ({ mode, names = [] }: VariableChoice) => mode !== "named" || names.length > 0

/** Se não há o que salvar. Confirmar a que veio da atualização é uma mudança. */
export const sameChoice = (a: VariableChoice, b: VariableChoice) =>
  a.mode === b.mode &&
  !a.unreviewed === !b.unreviewed &&
  (a.mode !== "named" || [...(a.names ?? [])].sort().join() === [...(b.names ?? [])].sort().join())

/** O que as tarefas recebem, para as listas. Só o dono sabe quais são: aos outros, a escolha basta. */
export function variablesSummary(t: { variablesMode?: OwnVariablesMode; variables?: VariableChoice }): string {
  const { variables } = t
  if (!variables) {
    return {
      none: "Não recebe as variáveis do dono",
      named: "Recebe algumas variáveis do dono",
      all: "Recebe todas as variáveis do dono",
    }[t.variablesMode ?? "none"]
  }
  const { mode, names = [] } = variables
  if (mode === "none") return "Não recebe as suas variáveis"
  if (mode === "all") return "Recebe todas as suas variáveis"
  return names.length === 1 ? "Recebe 1 variável sua" : `Recebe ${names.length} variáveis suas`
}
