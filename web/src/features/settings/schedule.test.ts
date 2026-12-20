import { describe, expect, it } from "vitest"

import { describeCron, formatNextRun, fromCron, toCron } from "./schedule"

describe("periodicidade", () => {
  it.each([
    ["0 * * * *", "hourly", "A cada hora"],
    ["30 9 * * *", "daily", "Todo dia, às 09:30"],
    ["0 18 * * 1-5", "weekdays", "De segunda a sexta, às 18:00"],
    ["5 7 * * 0", "weekly", "Toda semana, domingo às 07:05"],
    ["0 9 1 * *", "custom", "Cron 0 9 1 * *"],
  ])("%s vai e volta", (cron, frequency, text) => {
    const recurrence = fromCron(cron)
    expect(recurrence.frequency).toBe(frequency)
    expect(toCron(recurrence)).toBe(cron)
    expect(describeCron(cron)).toBe(text)
  })
})

it("diz quando será a próxima execução", () => {
  const now = new Date(2026, 11, 20, 10, 0)
  expect(formatNextRun(new Date(2026, 11, 20, 18, 0), now)).toBe("hoje às 18:00")
  expect(formatNextRun(new Date(2026, 11, 21, 9, 5), now)).toBe("amanhã às 09:05")
  expect(formatNextRun(new Date(2026, 11, 28, 9, 0), now)).toMatch(/28\/12 às 09:00$/)
})
