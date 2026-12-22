import { expect, it } from "vitest"

import { copyName, copySlug } from "./copy-name"

it.each([
  ["Acme", [], "Acme (cópia)"],
  ["Acme", ["Acme", "acme (CÓPIA)"], "Acme (cópia 2)"],
  ["Acme", ["Acme (cópia)", "Acme (cópia 2)"], "Acme (cópia 3)"],
  // A cópia da cópia continua sendo do original.
  ["Acme (cópia)", ["Acme", "Acme (cópia)"], "Acme (cópia 2)"],
  ["Acme (cópia 2)", [], "Acme (cópia)"],
])("o nome de %s com %j é %s", (name, taken, want) => {
  expect(copyName(name, taken, 60)).toBe(want)
})

it("encurta o nome para a marca caber, sem partir um emoji", () => {
  expect(copyName("abcdefghijkl", [], 12)).toBe("abcd (cópia)")
  expect(copyName("abcdefghijkl", ["abcd (cópia)"], 12)).toBe("ab (cópia 2)")
  expect(copyName("abc🚀🚀", [], 12)).toBe("abc🚀 (cópia)")
})

it.each([
  ["acme", [], 31, "acme-copia"],
  ["acme", ["acme-copia"], 31, "acme-copia-2"],
  ["acme-copia", ["acme", "acme-copia"], 31, "acme-copia-2"],
  ["acme-longo", [], 11, "acme-copia"],
])("o identificador de %s com %j é %s", (id, taken, max, want) => {
  expect(copySlug(id, taken, max)).toBe(want)
})
