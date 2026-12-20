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

/**
 * Mantém em `--app-height` a altura livre acima do teclado virtual, que cobre a
 * página sem mudar o tamanho dela: sem isso, ele esconderia o prompt do agente.
 */
export function useVisibleHeight() {
  useEffect(() => {
    const viewport = window.visualViewport
    if (!viewport) {
      return
    }
    const update = () => {
      // Com a página ampliada, a altura visível não diz nada sobre o teclado.
      if (viewport.scale === 1) {
        document.documentElement.style.setProperty("--app-height", `${Math.round(viewport.height)}px`)
        window.scrollTo(0, 0)
      }
    }
    update()
    viewport.addEventListener("resize", update)
    return () => viewport.removeEventListener("resize", update)
  }, [])
}
