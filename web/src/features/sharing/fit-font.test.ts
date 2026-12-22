import { expect, it } from "vitest"

import { fitFont, MIN_FONT } from "./fit-font"

const cell = { width: 0.6, height: 1.2 }

it.each([
  ["cabe folgado", { width: 4000, height: 4000 }, 16],
  ["a largura manda", { width: 720, height: 4000 }, 15],
  ["a altura manda", { width: 4000, height: 370 }, 12.5],
  ["num celular, para na menor e rola", { width: 380, height: 700 }, MIN_FONT],
])("%s", (_, area, want) => {
  expect(fitFont({ cols: 80, rows: 24 }, area, cell)).toBe(want)
})

it("sem medida ainda, usa a menor", () => {
  expect(fitFont({ cols: 80, rows: 24 }, { width: 0, height: 0 }, { width: 0, height: 0 })).toBe(MIN_FONT)
})
