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

function hostOf(url: string): string | null {
  try {
    return new URL(url).host
  } catch {
    return null
  }
}

/**
 * De qual servidor é o repositório. `gitHubUrl` é o endereço conectado, para
 * reconhecer um Enterprise Server; o que não é GitHub é tratado como GitLab.
 */
export function repoProvider(repoUrl: string, gitHubUrl?: string): ScmProvider {
  const host = hostOf(repoUrl)
  const isGitHub = host !== null && (host === "github.com" || host === hostOf(gitHubUrl ?? ""))
  return isGitHub ? "github" : "gitlab"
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
