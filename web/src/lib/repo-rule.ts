import type { RepoRule } from "@/lib/api/types"

export const ALL_REPOS: RepoRule = { all: true, only: [] }
export const NO_REPOS: RepoRule = { all: false, only: [] }

/** Se a entrada é o repositório ou um grupo dele; "acme" não alcança "acme-interno". */
export function covers(entry: string, name: string): boolean {
  const key = (text: string) => `${text.replace(/^https:\/\//i, "").toLowerCase()}/`
  return key(name).startsWith(key(entry))
}

export function sameRule(a: RepoRule, b: RepoRule): boolean {
  const key = (r: RepoRule) =>
    r.only
      .map((e) => e.toLowerCase())
      .sort()
      .join("\n")
  return a.all === b.all && key(a) === key(b)
}

/** "servidor/caminho" de uma URL ou de um endereço digitado, sem barras sobrando nem ".git". */
export function repoName(text: string): string {
  return text
    .trim()
    .replace(/^https:\/\//i, "")
    .replace(/\/+$/, "")
    .replace(/\.git$/i, "")
}

/**
 * Entrada de lista digitada, ou null se falta o servidor ou o caminho. Na lista
 * de uma conta (`host`), o servidor pode faltar, e um grupo pode ter ponto no
 * nome. Sem ela, um servidor sem ponto precisa do "https://", que fica na
 * entrada. Quem valida o resto é a plataforma.
 */
export function parseRepoEntry(text: string, host?: string): string | null {
  const url = /^https:\/\//i.test(text.trim())
  const name = repoName(text)
  const [first, ...path] = name.split("/")
  const complete = path.some(Boolean)
  if (!host) {
    const named = /[.:]/.test(first) || first === "localhost"
    return !complete || !(named || url) ? null : named ? name : `https://${name}`
  }
  const server = first.toLowerCase()
  if (url || server.includes(":") || server === host || server === host.split(":")[0]) {
    return complete ? name : null
  }
  return first ? `${host}/${name}` : null
}

/** A lista com mais uma entrada; um grupo substitui os repositórios dele. */
export function addEntry(only: string[], entry: string): string[] {
  return only.some((e) => covers(e, entry)) ? only : [...only.filter((e) => !covers(entry, e)), entry]
}

/** Se a pessoa já está escrevendo um endereço, e não um termo para procurar. */
export function isAddress(text: string): boolean {
  const [first, ...rest] = text.trim().split("/")
  return /^https?:/i.test(first) || (rest.length > 0 && /[.:]/.test(first))
}
