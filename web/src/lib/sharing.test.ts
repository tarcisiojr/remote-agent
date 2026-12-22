import { expect, it } from "vitest"

import { DAY, HOUR, MINUTE } from "./duration"
import { effectiveSharing, shareTimes, untilText, watchingText } from "./sharing"

it("o time desliga e encurta; o que ampliaria não conta", () => {
  expect(effectiveSharing()).toEqual({
    watch: { value: true, origin: "installation" },
    outsideTeam: { value: false, origin: "installation" },
    maxSeconds: { value: DAY, origin: "installation" },
  })
  expect(
    effectiveSharing({ outsideTeam: true, maxSeconds: 2 * HOUR }, { outsideTeam: false, maxSeconds: HOUR })
  ).toEqual({
    watch: { value: true, origin: "installation" },
    outsideTeam: { value: false, origin: "team" },
    maxSeconds: { value: HOUR, origin: "team" },
  })
  expect(effectiveSharing({ watch: false }, { watch: true, outsideTeam: true, maxSeconds: 7 * DAY })).toEqual({
    watch: { value: false, origin: "organization" },
    outsideTeam: { value: false, origin: "installation" },
    maxSeconds: { value: DAY, origin: "installation" },
  })
  expect(effectiveSharing({}, { watch: false }).watch).toEqual({ value: false, origin: "team" })
})

it("oferece os prazos que cabem e propõe duas horas, ou o máximo", () => {
  expect(shareTimes(DAY).options.map((o) => o.label)).toEqual([
    "30 minutos",
    "1 hora",
    "2 horas",
    "4 horas",
    "8 horas",
    "1 dia",
  ])
  expect(shareTimes(DAY).proposed).toBe(2 * HOUR)
  expect(shareTimes(20 * MINUTE)).toEqual({ options: [{ value: "1200", label: "20 minutos" }], proposed: 20 * MINUTE })
})

it("diz até quando, com o dia se não for hoje", () => {
  const now = new Date(2026, 11, 22, 14, 0)
  expect(untilText(new Date(2026, 11, 22, 16, 5).toISOString(), now)).toBe("16:05")
  expect(untilText(new Date(2026, 11, 23, 9, 0).toISOString(), now)).toBe("23/12 às 09:00")
})

it("diz quem está acompanhando", () => {
  expect(watchingText([])).toBe("")
  expect(watchingText(["Duda"])).toBe("Duda está acompanhando")
  expect(watchingText(["Duda", "Bia"])).toBe("Duda e Bia estão acompanhando")
  expect(watchingText(["Duda", "Bia", "Caio"])).toBe("Duda e mais 2 estão acompanhando")
})
