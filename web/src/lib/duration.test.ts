import { expect, it } from "vitest"

import { DAY, formatDuration, formatUntil, HOUR, MINUTE } from "./duration"

it("escreve o tempo na maior unidade exata", () => {
  expect([1, 45, MINUTE, 5400, HOUR, 8 * HOUR, DAY, 7 * DAY].map(formatDuration)).toEqual([
    "1 segundo",
    "45 segundos",
    "1 minuto",
    "90 minutos",
    "1 hora",
    "8 horas",
    "1 dia",
    "7 dias",
  ])
})

it("diz quanto falta, sem prometer mais do que há", () => {
  const now = new Date("2026-12-22T12:00:00Z")
  const until = (seconds: number) => formatUntil(new Date(now.getTime() + seconds * 1000), now)
  expect([-HOUR, 30, 90, HOUR + 59 * MINUTE, DAY, 2 * DAY - 1, 6 * DAY + 23 * HOUR].map(until)).toEqual([
    "em instantes",
    "em instantes",
    "em 1 minuto",
    "em 1 hora",
    "em 1 dia",
    "em 47 horas",
    "em 6 dias",
  ])
})
