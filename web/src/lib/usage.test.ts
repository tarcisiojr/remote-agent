import { describe, expect, it } from "vitest"

import type { UsageDay, UsageReport } from "./api/types"
import {
  axisTop,
  dayIn,
  formatGBHours,
  formatHours,
  formatShare,
  measuredFrom,
  periodRange,
  pointLabel,
  timeZoneName,
  usagePoints,
} from "./usage"

const days = (n: number, first = "2026-02-25"): UsageDay[] =>
  Array.from({ length: n }, (_, i) => ({
    date: new Date(Date.parse(first) + i * 86_400_000).toISOString().slice(0, 10),
    runSeconds: 1,
    cpuSeconds: 2,
    memoryMbSeconds: 3,
  }))

describe("período", () => {
  // Já é dia 1º em UTC, e ainda 28 de fevereiro em São Paulo.
  const now = new Date("2026-03-01T01:00:00Z")

  it("conta os dias no fuso de quem olha, com hoje incluído", () => {
    expect(dayIn("America/Sao_Paulo", now)).toBe("2026-02-28")
    expect(periodRange("7", "America/Sao_Paulo", now)).toEqual({ from: "2026-02-22", to: "2026-02-28" })
    expect(periodRange("7", "UTC", now)).toEqual({ from: "2026-02-23", to: "2026-03-01" })
    expect(periodRange("90", "UTC", now).from).toBe("2025-12-02")
  })

  it("o mês passado vai do primeiro ao último dia, também na virada do ano", () => {
    expect(periodRange("last-month", "America/Sao_Paulo", now)).toEqual({ from: "2026-01-01", to: "2026-01-31" })
    expect(periodRange("last-month", "UTC", now)).toEqual({ from: "2026-02-01", to: "2026-02-28" })
    expect(periodRange("last-month", "UTC", new Date("2026-01-10T12:00:00Z"))).toEqual({
      from: "2025-12-01",
      to: "2025-12-31",
    })
  })

  it("diz desde quando mede só se o período começa antes", () => {
    const report = { measuredSince: "2026-03-01T01:00:00Z", timeZone: "America/Sao_Paulo" } as UsageReport
    expect(measuredFrom({ ...report, from: "2026-02-20" })).toBe("2026-02-28")
    expect(measuredFrom({ ...report, from: "2026-02-28" })).toBeUndefined()
  })

  it("escreve o fuso por extenso", () => {
    expect(timeZoneName("America/Sao_Paulo", now)).toMatch(/Brasília/)
  })
})

describe("números", () => {
  it("mostra horas com uma casa, sem esconder o que é pouco", () => {
    expect(formatHours(0)).toBe("0")
    expect(formatHours(30)).toBe("< 0,1")
    expect(formatHours(5400)).toBe("1,5")
    expect(formatHours(3600 * 12345)).toBe("12.345")
    expect(formatGBHours(4096 * 7200)).toBe("8")
  })

  it("mostra a parte do todo", () => {
    expect(formatShare(1, 3)).toBe("33%")
    expect(formatShare(1, 1000)).toBe("< 1%")
    expect(formatShare(0, 0)).toBe("0%")
  })

  it("o eixo termina num número redondo", () => {
    expect([0, 0.03, 1, 3, 48, 614].map(axisTop)).toEqual([1, 0.05, 1, 5, 50, 1000])
  })
})

describe("pontos do gráfico", () => {
  it("um por dia", () => {
    const points = usagePoints(days(30), false)
    expect(points).toHaveLength(30)
    expect(pointLabel(points[0])).toBe("25 de fevereiro")
  })

  it("um por semana, sem perder nada, com a mais recente inteira", () => {
    const points = usagePoints(days(90), true)
    expect(points).toHaveLength(13)
    expect(points[0].runSeconds).toBe(6)
    expect(points[12].runSeconds).toBe(7)
    expect(points.reduce((sum, p) => sum + p.memoryMbSeconds, 0)).toBe(270)
    expect(pointLabel(points[0])).toBe("25 de fevereiro a 2 de março")
    expect(pointLabel(points[1])).toBe("3 a 9 de março")
  })

  it("nenhum sem dias", () => {
    expect(usagePoints([], true)).toEqual([])
  })
})
