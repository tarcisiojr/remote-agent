import type { Unsent, WorkspaceChanges } from "./api/types"

/** O maior resumo que a API aceita. */
export const MAX_SUMMARY = 4000
/** Quantos commits entram na proposta de resumo. */
const PROPOSED_COMMITS = 20

/**
 * A proposta de resumo, com o que a pessoa já ia contar: o assunto, os commits e como
 * o agente terminou, se o client o informa. As instruções dadas ao agente ficam de fora.
 */
export function draftSummary(title: string, { commits, activity }: WorkspaceChanges): string {
  const done = (activity ?? [])
    .filter((a) => a.kind === "done" && a.detail && !a.subagent)
    .sort((a, b) => Date.parse(b.at) - Date.parse(a.at))[0]?.detail
  const parts = [
    title,
    commits.length > 0 &&
      ["Feito:", ...commits.slice(0, PROPOSED_COMMITS).map((c) => `- ${c.subject}`)].join("\n") +
        (commits.length > PROPOSED_COMMITS ? `\n- e mais ${commits.length - PROPOSED_COMMITS} commits` : ""),
    done && `Onde o agente parou:\n${done}`,
    "Falta:\n- ",
  ]
  const text = parts.filter(Boolean).join("\n\n")
  // O que passa do limite sai do meio, e não do "Falta", que a pessoa preenche.
  return text.length <= MAX_SUMMARY ? text : `${text.slice(0, MAX_SUMMARY - 200).trimEnd()}…\n\n${parts.at(-1)}`
}

/** O que não vai com o branch: "2 commits e 1 arquivo". Vazio, nada. */
export function leftBehind({ commits, files, stashes }: Unsent): string {
  const count = (n: number, one: string, many: string) => (n > 0 ? [`${n} ${n === 1 ? one : many}`] : [])
  const parts = [
    ...count(commits, "commit", "commits"),
    ...count(files, "arquivo", "arquivos"),
    ...count(stashes, "stash", "stashes"),
  ]
  return new Intl.ListFormat("pt-BR").format(parts)
}

/** O que falta enviar, para quem vai decidir se passa assim mesmo; null, nada. */
export function unsentText(unsent: Unsent | undefined): string | null {
  if (!unsent) return "Não foi possível conferir se falta enviar algo."
  const what = leftBehind(unsent)
  if (!what) return null
  const one = unsent.commits + unsent.files + unsent.stashes === 1
  return `${what} só ${one ? "existe" : "existem"} nesta sandbox e não ${one ? "vai" : "vão"}.`
}

/** Por que o branch da sandbox não pode ser passado adiante, com o que fazer; null, pode. */
export function branchProblem({ repo, branch, sent }: WorkspaceChanges): string | null {
  if (!repo) return "Não há um repositório na pasta de trabalho desta sandbox."
  if (sent === undefined) {
    return "Esta sandbox é de uma versão anterior e não diz se o branch foi enviado. Envie-o, crie outra sandbox nesse branch e passe adiante por ela."
  }
  if (!branch || branch === "HEAD") return "O trabalho não está em um branch. Crie um, envie-o e tente de novo."
  if (!sent) return `O servidor de código ainda não tem o branch ${branch}. Envie-o e tente de novo.`
  return null
}
