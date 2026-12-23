import { expect, it } from "vitest"

import { daysOptions, daysText, retentionTexts } from "./retention"

it("diz os prazos em palavras", () => {
  expect([0, 1, 90, 365, 730, 400].map(daysText)).toEqual([
    "Para sempre",
    "1 dia",
    "90 dias",
    "1 ano",
    "2 anos",
    "400 dias",
  ])
})

it("oferece só prazos que a instalação aceita, com o de hoje e o padrão", () => {
  const labels = daysOptions([180, 365, 730, 0], 365, 500, 0).map((o) => o.label)
  expect(labels).toEqual(["1 ano", "500 dias", "2 anos", "Para sempre (padrão)"])
})

it("conta o que sai, só do que há", () => {
  expect(retentionTexts({ audit: 1200, tasks: 1, usage: 0, shortens: true })).toEqual([
    "1.200 registros da auditoria",
    "1 tarefa ou revisão encerrada",
  ])
  expect(retentionTexts({ audit: 0, tasks: 0, usage: 0, shortens: true })).toEqual([])
})
