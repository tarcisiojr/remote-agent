export type ScmProvider = "gitlab" | "github"

interface ScmTerms {
  name: string
  /** Como o servidor chama o pedido de revisão. */
  request: string
  short: string
  /** Símbolo antes do número do pedido. */
  mark: string
}

export const SCM: Record<ScmProvider, ScmTerms> = {
  gitlab: { name: "GitLab", request: "merge request", short: "MR", mark: "!" },
  github: { name: "GitHub", request: "pull request", short: "PR", mark: "#" },
}

export function hostOf(url: string): string | null {
  try {
    return new URL(url).host
  } catch {
    return null
  }
}

/**
 * De qual servidor é o repositório. As contas conectadas reconhecem um servidor
 * próprio, como um GitHub Enterprise Server; o desconhecido é tratado como GitLab.
 */
export function repoProvider(
  repoUrl: string,
  connections: readonly { provider: ScmProvider; baseUrl: string }[] = []
): ScmProvider {
  const host = hostOf(repoUrl)
  if (host === "github.com") return "github"
  return (host && connections.find((c) => hostOf(c.baseUrl) === host)?.provider) || "gitlab"
}

/** Separa os grupos ou organizações digitados, sem barras sobrando nem repetição. */
export function parseScopes(text: string): string[] {
  const scopes = text.split(/[\s,;]+/).map((s) => s.replace(/^\/+|\/+$/g, ""))
  return [...new Set(scopes.filter(Boolean))]
}

/** Separa usuários digitados com vírgula, espaço ou quebra de linha, sem "@" e sem repetir. */
export function parseUsernames(text: string): string[] {
  const seen = new Map<string, string>()
  for (const raw of text.split(/[\s,;]+/)) {
    const name = raw.replace(/^@/, "")
    if (name && !seen.has(name.toLowerCase())) seen.set(name.toLowerCase(), name)
  }
  return [...seen.values()]
}
