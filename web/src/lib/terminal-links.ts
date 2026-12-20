const URL_START = /https?:\/\//g
const URL_CHARS = /^[\w\-.~:/?#[\]@!$&'()*+,;=%]+/
const TRAILING = /[.,;:!?)\]']+$/

/** Endereço achado na tela; linhas e colunas contam a partir de zero. */
export interface TerminalLink {
  url: string
  start: { row: number; col: number }
  /** Última posição ocupada. */
  end: { row: number; col: number }
}

/**
 * Endereços visíveis no terminal, na ordem da tela. Um endereço longo, como o
 * de um login, ocupa várias linhas: a continuação é a linha seguinte a uma que
 * chegou até a borda.
 */
export function findLinks(rows: string[], cols: number): TerminalLink[] {
  const found: TerminalLink[] = []
  rows.forEach((row, index) => {
    for (const match of row.matchAll(URL_START)) {
      const parts = [URL_CHARS.exec(row.slice(match.index))?.[0] ?? ""]
      let end = match.index + parts[0].length
      while (end >= cols - 1 && index + parts.length < rows.length) {
        const part = URL_CHARS.exec(rows[index + parts.length])?.[0]
        if (!part) {
          break
        }
        parts.push(part)
        end = part.length
      }
      const raw = parts.join("")
      const url = raw.replace(TRAILING, "")
      if (URL.canParse(url)) {
        found.push({
          url,
          start: { row: index, col: match.index },
          end: { row: index + parts.length - 1, col: Math.max(0, end - 1 - (raw.length - url.length)) },
        })
      }
    }
  })
  return found
}

/** Endereços sem repetição, do mais recente ao mais antigo. */
export function recentUrls(links: TerminalLink[]): string[] {
  return [...new Set(links.map((l) => l.url).reverse())]
}

const AUTH = /oauth|authorize|\/(log|sign)-?in\b|\/device\b|\/(sso|auth|activate)\b/i

/**
 * Página de login que o agente mostrou, se houver. Vale para qualquer agente:
 * só depende de o endereço parecer o de uma autenticação.
 */
export function authLink(links: TerminalLink[]): string | null {
  return recentUrls(links).find((url) => AUTH.test(new URL(url).pathname)) ?? null
}
