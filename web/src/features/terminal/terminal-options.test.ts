import { describe, expect, it } from "vitest"

import { terminalOptions } from "./terminal-options"

describe("terminalOptions", () => {
  it("no desktop não passa overviewRuler, para o xterm usar o padrão", () => {
    expect("overviewRuler" in terminalOptions(false, {})).toBe(false)
  })

  it("no toque estreita a faixa da barra de rolagem", () => {
    expect(terminalOptions(true, {}).overviewRuler).toEqual({ width: 1 })
  })

  it("mantém o contraste mínimo e o tema recebido", () => {
    const options = terminalOptions(false, { background: "#111" })
    expect(options.minimumContrastRatio).toBe(4.5)
    expect(options.theme).toEqual({ background: "#111" })
  })
})
