import { useEffect, useRef, useState, type SyntheticEvent } from "react"

import { useMe } from "@/features/auth/auth-gate"
import { useShareTeams } from "@/features/teams/use-teams"
import type { CopyContext } from "./drafts"

/**
 * O que está sendo duplicado. Ao fechar, o foco volta a quem abriu: por isso a
 * lista fica montada, escondida, quando o formulário toma o lugar dela.
 */
export function useDuplicate<T>() {
  const [copying, setCopying] = useState<T | null>(null)
  const origin = useRef<HTMLElement | null>(null)
  useEffect(() => {
    if (copying) return
    origin.current?.focus()
    origin.current = null
  }, [copying])
  return {
    copying,
    start: (item: T, from: HTMLElement | null) => {
      origin.current = from
      setCopying(item)
    },
    close: () => setCopying(null),
    /** Fecha sem devolver o foco: outra coisa na tela o recebe, como o segredo que acabou de sair. */
    leave: () => {
      origin.current = null
      setCopying(null)
    },
  }
}

/** Quem copia, para as funções de `drafts.ts`. */
export function useCopyContext(): CopyContext {
  const me = useMe()
  return { meId: me.id, shareTeams: useShareTeams().map((t) => t.id) }
}

/** Leva o foco ao campo e seleciona a sugestão, para digitar por cima. */
export function focusField(id: string) {
  const field = document.getElementById(id)
  field?.focus()
  if (field instanceof HTMLInputElement) field.select()
}

/** Esc fecha, menos quando ele é de uma lista ou de um diálogo aberto por cima. */
export function onEscape(close: () => void) {
  return (e: SyntheticEvent<HTMLElement, KeyboardEvent>) => {
    const target = e.target as HTMLElement
    const elsewhere = !e.currentTarget.contains(target) || target.getAttribute("aria-expanded") === "true"
    if (e.nativeEvent.key !== "Escape" || elsewhere || e.defaultPrevented) return
    e.preventDefault()
    close()
  }
}
