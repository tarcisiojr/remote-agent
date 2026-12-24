import { describe, expect, it } from "vitest"

import type { Lifecycle } from "./api"
import { BLUEPRINT_SIZE, lifecycleText, sizeLabel, sizeOptions } from "./lifecycle"

const now = new Date("2026-12-22T12:00:00Z")
const later = (days: number) => new Date(now.getTime() + days * 86_400_000).toISOString()
const text = (lifecycle?: Lifecycle) => lifecycleText(lifecycle, now)

describe("lifecycleText", () => {
  it("não diz nada quando nenhuma regra alcança a sandbox", () => {
    expect(text(undefined)).toBeNull()
    expect(text({})).toBeNull()
  })

  it("dá a data da exclusão e de quem é o prazo", () => {
    expect(text({ deleteAt: later(5), deleteNoticed: true, origin: "team" })).toEqual({
      short: "será apagada em 5 dias",
      full: "Será apagada em 27 de dezembro (em 5 dias), se ninguém a retomar. Prazo do time.",
    })
    expect(text({ deleteAt: later(3), done: true })?.full).toContain("a tarefa foi concluída")
  })

  it("só leva à lista a exclusão próxima ou já avisada", () => {
    expect(text({ deleteAt: later(20) })?.short).toBeUndefined()
    expect(text({ deleteAt: later(20), deleteNoticed: true })?.short).toBe("será apagada em 20 dias")
  })

  it("explica por que ela não será apagada", () => {
    expect(text({ hold: "pinned" })?.short).toBeUndefined()
    expect(text({ hold: "unsent" })?.full).toContain("não foi enviado")
    expect(text({ hold: "unknown" })?.short).toBe("trabalho não conferido")
  })

  it("explica o que a segura ligada e quando será suspensa", () => {
    expect(text({ awake: "busy" })?.full).toContain("o agente roda um comando")
    expect(text({ awake: "terminal" })?.full).toContain("terminal aberto")
    expect(text({ awake: "editor" })?.full).toContain("um editor conectado")
    expect(text({ awake: "unseen" })?.full).toContain("Sem contato")
    expect(text({ awake: "kept", suspendAt: later(1) })?.full).toMatch(/^Mantida ligada até 23\/12/)
    expect(text({ suspendAt: later(0.125), origin: "organization" })?.full).toBe(
      "Será suspensa em 3 horas se continuar sem uso. Prazo da organização."
    )
    expect(text({ suspendAt: later(0.01), done: true })?.full).toContain("a tarefa foi concluída")
  })
})

it("descreve os tamanhos e põe o do blueprint primeiro", () => {
  expect(sizeLabel({ name: "Pequeno", cpus: 1, memoryMb: 1536 })).toBe("Pequeno · 1 CPU · 1536 MB")
  expect(sizeOptions([{ name: "Médio", cpus: 2, memoryMb: 4096 }])).toEqual([
    { value: BLUEPRINT_SIZE, label: "O do blueprint" },
    { value: "Médio", label: "Médio · 2 CPUs · 4 GB" },
  ])
})
