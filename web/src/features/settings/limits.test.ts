import { describe, expect, it } from "vitest"

import { DONE_KEEP_PRESETS, durationOptions, formatDuration } from "./limits"

describe("formatDuration", () => {
  it.each([
    [60, "1 minuto"],
    [5400, "90 minutos"],
    [3600, "1 hora"],
    [172800, "2 dias"],
    [45, "45 segundos"],
  ])("%d segundos: %s", (seconds, text) => expect(formatDuration(seconds)).toBe(text))
})

describe("durationOptions", () => {
  it("inclui o valor atual, marca o padrão e deixa 'nunca' por último", () => {
    const options = durationOptions(DONE_KEEP_PRESETS, 5 * 86400, 7 * 86400, "Nunca apagar")
    expect(options.map((o) => o.label)).toEqual([
      "1 dia",
      "3 dias",
      "5 dias",
      "7 dias (padrão)",
      "14 dias",
      "30 dias",
      "Nunca apagar",
    ])
  })
})
