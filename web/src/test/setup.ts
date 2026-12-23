import "@testing-library/jest-dom/vitest"
import { cleanup, configure } from "@testing-library/react"
import { afterEach } from "vitest"

afterEach(cleanup)

// Quanto findBy e waitFor esperam pelo que já vai aparecer. O 1 s de fábrica acaba
// numa máquina ocupada; o que não aparece continua reprovando.
configure({ asyncUtilTimeout: 5000 })

// O jsdom não tem matchMedia: as consultas respondem como num desktop com mouse.
if (!window.matchMedia) {
  window.matchMedia = (query: string) =>
    ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }) as MediaQueryList
}
