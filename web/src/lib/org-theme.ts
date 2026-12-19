const LINK_ID = "org-theme"

/** Tempo máximo esperando o tema antes de mostrar a interface com o padrão. */
const LOAD_TIMEOUT_MS = 1500

/**
 * Aplica a folha de estilo do tema da empresa e espera ela carregar. A folha
 * anterior só sai depois, para a tela não piscar com o tema padrão. Nunca
 * rejeita: se o carregamento falhar ou demorar, a interface segue como está.
 *
 * @returns `true` se o tema carregou.
 */
export function applyThemeCss(href: string, timeoutMs = LOAD_TIMEOUT_MS): Promise<boolean> {
  const previous = document.getElementById(LINK_ID)
  const link = document.createElement("link")
  link.rel = "stylesheet"
  // O parâmetro evita reaproveitar a folha antiga logo depois de uma troca.
  link.href = href.startsWith("data:") ? href : `${href}?t=${Date.now()}`
  return new Promise((resolve) => {
    let settled = false
    const finish = (loaded: boolean) => {
      if (settled) return
      settled = true
      window.clearTimeout(timer)
      if (loaded) {
        previous?.remove()
        link.id = LINK_ID
        // O terminal relê as cores quando a classe do documento é reescrita.
        document.documentElement.setAttribute("class", document.documentElement.className)
      } else {
        link.remove()
      }
      resolve(loaded)
    }
    const timer = window.setTimeout(() => finish(false), timeoutMs)
    link.addEventListener("load", () => finish(true))
    link.addEventListener("error", () => finish(false))
    document.head.append(link)
  })
}
