import { describe, expect, it } from "vitest"

import { contrastRatio, oklchToLinearRgb, parseOklch, readCssVariables } from "./color"

describe("parseOklch", () => {
  it("lê luminosidade em fração e em porcentagem", () => {
    expect(parseOklch("oklch(0.5 0.1 120)")).toEqual({ l: 0.5, c: 0.1, h: 120 })
    expect(parseOklch("oklch(50% 0.1 120)")).toEqual({ l: 0.5, c: 0.1, h: 120 })
  })

  it("aceita alfa e unidade deg", () => {
    expect(parseOklch("oklch(0.9 0 0deg / 10%)")).toEqual({ l: 0.9, c: 0, h: 0 })
  })

  it("rejeita formatos desconhecidos", () => {
    expect(parseOklch("#ffffff")).toBeNull()
    expect(parseOklch("oklch(abc)")).toBeNull()
  })
})

describe("oklchToLinearRgb", () => {
  it("converte branco e preto nos extremos", () => {
    const white = oklchToLinearRgb({ l: 1, c: 0, h: 0 })
    const black = oklchToLinearRgb({ l: 0, c: 0, h: 0 })
    expect(white.r).toBeCloseTo(1, 3)
    expect(white.g).toBeCloseTo(1, 3)
    expect(black.b).toBeCloseTo(0, 6)
  })

  it("recorta cores fora da gama sRGB", () => {
    const vivid = oklchToLinearRgb({ l: 0.7, c: 0.5, h: 150 })
    for (const v of Object.values(vivid)) {
      expect(v).toBeGreaterThanOrEqual(0)
      expect(v).toBeLessThanOrEqual(1)
    }
  })
})

describe("contrastRatio", () => {
  it("dá 21 entre preto e branco e 1 entre cores iguais", () => {
    const white = { l: 1, c: 0, h: 0 }
    const black = { l: 0, c: 0, h: 0 }
    expect(contrastRatio(black, white)).toBeCloseTo(21, 0)
    expect(contrastRatio(white, black)).toBeCloseTo(21, 0)
    expect(contrastRatio(white, white)).toBeCloseTo(1, 5)
  })
})

describe("readCssVariables", () => {
  const css = ":root {\n  --a: oklch(1 0 0);\n  --b-c: 1rem;\n}\n.dark {\n  --a: oklch(0 0 0);\n}"

  it("lê as variáveis do bloco pedido", () => {
    expect(readCssVariables(css, ":root")).toEqual({ a: "oklch(1 0 0)", "b-c": "1rem" })
    expect(readCssVariables(css, ".dark")).toEqual({ a: "oklch(0 0 0)" })
  })

  it("devolve vazio quando o seletor não existe", () => {
    expect(readCssVariables(css, ".light")).toEqual({})
  })
})
