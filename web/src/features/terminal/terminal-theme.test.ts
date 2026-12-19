import { afterEach, describe, expect, it, vi } from "vitest"

import { readTerminalTheme } from "./terminal-theme"

afterEach(() => vi.restoreAllMocks())

describe("readTerminalTheme", () => {
  it("converte os tokens --terminal-* em rgb pelo canvas", () => {
    document.documentElement.style.setProperty("--terminal-background", "oklch(0.99 0 0)")
    const ctx = {
      clearRect: vi.fn(),
      fillRect: vi.fn(),
      fillStyle: "",
      getImageData: vi.fn(() => ({ data: [10, 20, 30, 255] })),
    }
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(ctx as unknown as CanvasRenderingContext2D)

    const theme = readTerminalTheme()
    expect(theme.background).toBe("rgb(10, 20, 30)")
    // Token ausente não vira cor.
    expect(theme.foreground).toBeUndefined()
  })

  it("devolve cores indefinidas quando o canvas não existe", () => {
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(null)
    document.documentElement.style.setProperty("--terminal-background", "oklch(0.99 0 0)")
    expect(readTerminalTheme().background).toBeUndefined()
  })
})
