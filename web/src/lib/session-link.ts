/** Sandbox (e sessão, se informada) que um endereço da interface abre. */
export interface SessionLink {
  sandboxId: string
  name?: string
}

const PENDING = "remote-agents:link"
const PATTERN = /^#\/sandbox\/([a-z0-9-]{1,64})(?:\/([^/]{1,200}))?$/

export function parseSessionLink(hash: string): SessionLink | null {
  const match = PATTERN.exec(hash)
  if (!match) return null
  try {
    return { sandboxId: match[1], ...(match[2] && { name: decodeURIComponent(match[2]) }) }
  } catch {
    return null
  }
}

export function sessionHash(link: SessionLink): string {
  return `#/sandbox/${link.sandboxId}${link.name ? `/${encodeURIComponent(link.name)}` : ""}`
}

/** Guarda o endereço aberto: o login passa por outro site e o perderia. */
export function rememberLink(hash: string, storage: Storage = sessionStorage) {
  if (parseSessionLink(hash)) storage.setItem(PENDING, hash)
}

/** Devolve o endereço guardado, uma vez só. */
export function takeLink(storage: Storage = sessionStorage): SessionLink | null {
  const hash = storage.getItem(PENDING)
  storage.removeItem(PENDING)
  return hash ? parseSessionLink(hash) : null
}
