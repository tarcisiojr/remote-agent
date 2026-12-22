import { useMutationState } from "@tanstack/react-query"

import type { SessionView } from "./model"

/** Identifica os pedidos de encerrar sessão, venham da barra do terminal ou da lateral. */
export const END_SESSION = ["end-session"]

/** Chaves das sessões que estão sendo encerradas agora. */
export function useEndingSessions(): string[] {
  return useMutationState({
    filters: { mutationKey: END_SESSION, status: "pending" },
    select: (m) => (m.state.variables as SessionView).key,
  })
}

/** De que sessão é a linha ou o botão que contém o elemento. */
const sessionOf = (el: Element | null) => el?.closest<HTMLElement>("[data-session-key]")?.dataset.sessionKey

/**
 * Linha da barra lateral que fica com o foco quando a da sessão some: a
 * seguinte da mesma sandbox, a anterior ou a própria sandbox.
 */
function rowBeside(key: string): HTMLElement | null {
  const rows = [...document.querySelectorAll<HTMLElement>("[data-search-row]")]
  const index = rows.findIndex((row) => sessionOf(row) === key)
  // Com a barra recolhida, o foco iria para fora da tela.
  if (index === -1 || rows[index].closest('[data-slot="sidebar"][data-state="collapsed"]')) {
    return null
  }
  const next = rows[index + 1]
  return next && sessionOf(next) ? next : rows[index - 1]
}

/**
 * Tira o foco do que vai sumir com a sessão e devolve para onde ele deve ir. Se
 * a pessoa já foi para outro lugar, como um terminal, o foco fica com ela.
 */
export function leaveSession(key: string): HTMLElement | null {
  const row = rowBeside(key)
  const active = document.activeElement
  if (active === document.body || sessionOf(active) === key) {
    row?.focus()
  }
  return row
}
