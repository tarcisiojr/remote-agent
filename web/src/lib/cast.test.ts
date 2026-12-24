import { expect, it } from "vitest"

import { eventsUntil, parseCast, timeline } from "./cast"

const cast = (...events: unknown[]) =>
  [JSON.stringify({ version: 2, width: 80, height: 24 }), ...events.map((e) => JSON.stringify(e)), ""].join("\n")

it("lê a saída e o tamanho da tela, e ignora o que não conhece", () => {
  expect(parseCast(cast([0.5, "o", "oi"], [1, "r", "100x30"], [2, "i", "tecla"], [3, "o", "fim"]))).toEqual({
    cols: 80,
    rows: 24,
    events: [
      { at: 0.5, output: "oi" },
      { at: 1, size: { cols: 100, rows: 30 } },
      { at: 3, output: "fim" },
    ],
  })
})

it("não deixa o arquivo pedir uma tela sem limite, nem voltar no tempo", () => {
  const { events } = parseCast(cast([5, "o", "a"], [2, "o", "b"], [6, "r", "999999x0"], [7, "r", "x"]))
  expect(events).toEqual([
    { at: 5, output: "a" },
    { at: 5, output: "b" },
    { at: 6, size: { cols: 1000, rows: 1 } },
    { at: 7, size: { cols: 1, rows: 1 } },
  ])
})

it("recusa outro formato e uma linha quebrada", () => {
  expect(() => parseCast('{"version":1}\n')).toThrow("O formato da gravação não é conhecido.")
  expect(() => parseCast(cast([1, "o", "a"]) + '[2,"o"')).toThrow()
})

it("encurta só as pausas longas", () => {
  const { events } = parseCast(cast([0, "o", "a"], [0.8, "o", "b"], [60, "o", "c"], [60.5, "o", "d"]))
  expect(timeline(events, false)).toEqual([0, 0.8, 60, 60.5])
  expect(timeline(events, true).map((t) => Number(t.toFixed(3)))).toEqual([0, 0.8, 1.8, 2.3])
})

it("conta os eventos até um instante", () => {
  const times = [0, 1, 1, 3]
  expect([-1, 0, 1, 2, 3, 9].map((t) => eventsUntil(times, t))).toEqual([0, 1, 3, 3, 4, 4])
})
