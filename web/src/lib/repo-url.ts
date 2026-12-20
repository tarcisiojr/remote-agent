/** Valida a URL do repositório (opcional); devolve a mensagem de erro ou null. */
export function validateRepoUrl(url: string): string | null {
  if (url === "") {
    return null
  }
  try {
    const u = new URL(url)
    const parts = u.pathname.split("/").filter(Boolean)
    if (u.protocol !== "https:" || u.username || u.password || parts.length < 2) {
      return "Use a URL HTTPS do projeto, sem usuário ou senha (ex.: https://gitlab.com/grupo/projeto.git)."
    }
    return null
  } catch {
    return "URL inválida."
  }
}
