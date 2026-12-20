import { useEffect, useSyncExternalStore } from "react"

const QUERY = "(pointer: coarse)"

function subscribe(onChange: () => void) {
  const mql = window.matchMedia(QUERY)
  mql.addEventListener("change", onChange)
  return () => mql.removeEventListener("change", onChange)
}

/** Informa se o apontador principal é o dedo (celular ou tablet). */
export function useIsTouch(): boolean {
  return useSyncExternalStore(
    subscribe,
    () => window.matchMedia(QUERY).matches,
    () => false
  )
}

/** Campos que abrem o teclado virtual, inclusive o do terminal. */
const EDITABLE = "input, textarea, select, [contenteditable='true']"

/** O iPad pode avisar uma altura do meio da animação do teclado, e nenhuma depois. */
const RECHECK_MS = [100, 400, 1000]

/**
 * Mantém em `--app-height` a altura livre acima do teclado virtual, que cobre a
 * página sem mudar o tamanho dela: sem isso, ele esconderia o prompt do agente.
 * Sem um campo em foco não há teclado, e a tela volta à altura inteira.
 */
export function useVisibleHeight() {
  useEffect(() => {
    const viewport = window.visualViewport
    if (!viewport) {
      return
    }
    const root = document.documentElement.style
    const measure = () => {
      // Com a página ampliada, a altura visível não diz nada sobre o teclado.
      if (viewport.scale !== 1) {
        return
      }
      if (document.activeElement?.matches(EDITABLE)) {
        root.setProperty("--app-height", `${Math.round(viewport.height)}px`)
      } else {
        root.removeProperty("--app-height")
      }
      window.scrollTo(0, 0)
    }
    let timers: number[] = []
    const update = () => {
      timers.forEach(clearTimeout)
      measure()
      timers = RECHECK_MS.map((ms) => window.setTimeout(measure, ms))
    }
    // Entre um campo e outro, o foco passa por um instante em lugar nenhum.
    const onFocus = () => {
      timers.forEach(clearTimeout)
      timers = [0, ...RECHECK_MS].map((ms) => window.setTimeout(measure, ms))
    }
    update()
    viewport.addEventListener("resize", update)
    document.addEventListener("focusin", onFocus)
    document.addEventListener("focusout", onFocus)
    return () => {
      timers.forEach(clearTimeout)
      viewport.removeEventListener("resize", update)
      document.removeEventListener("focusin", onFocus)
      document.removeEventListener("focusout", onFocus)
      root.removeProperty("--app-height")
    }
  }, [])
}
