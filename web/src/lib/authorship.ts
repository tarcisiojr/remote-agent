import type { Authorship, AuthorshipPart, AuthorshipPolicy, PolicyOrigin } from "./api/types"
import examples from "./authorship-examples.json"

/** O mesmo texto que o control plane compõe: um teste de lá confere este arquivo. */
export const AUTHORSHIP_EXAMPLES = examples

/** O valor que vale e de quem ele é, como o control plane decide. Repetir o que se herdaria não é mudar. */
function setting<T>(value: T, organization?: T, team?: T): { value: T; origin: PolicyOrigin } {
  const inherited = organization ?? value
  if (team !== undefined && team !== inherited) return { value: team, origin: "team" }
  return { value: inherited, origin: organization === undefined ? "installation" : "organization" }
}

/** Junta a organização e o time, se ela o deixa mudar. */
export function effectiveAuthorship(organization: Authorship = {}, team: Authorship = {}): AuthorshipPolicy {
  const own = organization.teamsChange ? team : {}
  const part = (key: AuthorshipPart) => setting(true, organization[key], own[key])
  return {
    commit: part("commit"),
    mergeRequest: part("mergeRequest"),
    comment: part("comment"),
    sessionLink: part("sessionLink"),
    label: setting("", organization.label, own.label),
    teamsChange: organization.teamsChange ?? false,
  }
}

/** O que há de errado com a label, como a API confere. */
export function labelError(label: string): string | undefined {
  if (label.includes(",")) return "A label não pode ter vírgula."
  return [...label].length > 64 ? "A label tem até 64 caracteres." : undefined
}
