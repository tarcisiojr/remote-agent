/** Sandbox (e sessão, se informada) que um endereço da interface abre. */
export interface SessionLink {
  sandboxId: string
  name?: string
}

/** Sessão de outra pessoa que um endereço da interface abre, pelo convite. */
export interface SharedLink {
  shareId: string
}

/** Trabalho oferecido à pessoa, que um endereço da interface abre. */
export interface HandoffLink {
  handoffId: string
}

export type AppLink = SessionLink | SharedLink | HandoffLink

const PENDING = "remote-agents:link"
const PATTERN = /^#\/sandbox\/([a-z0-9-]{1,64})(?:\/([^/]{1,200}))?$/

const SHARED = /^#\/compartilhada\/([a-z0-9]{1,64})$/
const RECEIVED = /^#\/recebida\/([a-z0-9-]{1,64})$/

export function parseSessionLink(hash: string): AppLink | null {
  const shared = SHARED.exec(hash)
  if (shared) return { shareId: shared[1] }
  const received = RECEIVED.exec(hash)
  if (received) return { handoffId: received[1] }
  const match = PATTERN.exec(hash)
  if (!match) return null
  try {
    return { sandboxId: match[1], ...(match[2] && { name: decodeURIComponent(match[2]) }) }
  } catch {
    return null
  }
}

export function sessionHash(link: AppLink): string {
  if ("handoffId" in link) return `#/recebida/${link.handoffId}`
  if ("shareId" in link) return `#/compartilhada/${link.shareId}`
  return `#/sandbox/${link.sandboxId}${link.name ? `/${encodeURIComponent(link.name)}` : ""}`
}

/** Guarda o endereço aberto: o login passa por outro site e o perderia. */
export function rememberLink(hash: string, storage: Storage = sessionStorage) {
  if (parseSessionLink(hash)) storage.setItem(PENDING, hash)
}

/** Devolve o endereço guardado, uma vez só. */
export function takeLink(storage: Storage = sessionStorage): AppLink | null {
  const hash = storage.getItem(PENDING)
  storage.removeItem(PENDING)
  return hash ? parseSessionLink(hash) : null
}
