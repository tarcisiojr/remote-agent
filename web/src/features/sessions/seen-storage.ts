import type { SeenMap } from "./model"

/**
 * Persistência local de "quando vi cada sessão". É só uma conveniência por
 * navegador: se o storage estiver bloqueado, a interface segue funcionando.
 */

const STORAGE_KEY = "remote-agents:seen-sessions"

export function loadSeen(storage: Pick<Storage, "getItem"> | undefined = safeLocalStorage()): SeenMap {
  try {
    const raw = storage?.getItem(STORAGE_KEY)
    if (!raw) {
      return {}
    }
    const parsed: unknown = JSON.parse(raw)
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      return Object.fromEntries(
        Object.entries(parsed).filter((entry): entry is [string, string] => typeof entry[1] === "string")
      )
    }
  } catch {
    // storage indisponível ou conteúdo corrompido: começa do zero
  }
  return {}
}

export function saveSeen(seen: SeenMap, storage: Pick<Storage, "setItem"> | undefined = safeLocalStorage()): void {
  try {
    storage?.setItem(STORAGE_KEY, JSON.stringify(seen))
  } catch {
    // storage cheio ou bloqueado: a marca vale só nesta aba
  }
}

function safeLocalStorage(): Storage | undefined {
  try {
    return window.localStorage
  } catch {
    return undefined
  }
}
