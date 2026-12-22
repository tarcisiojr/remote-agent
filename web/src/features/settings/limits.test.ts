import { describe, expect, it } from "vitest"

import { DONE_KEEP_PRESETS, durationOptions, effectTexts, KEEP_ON_PRESETS, usageText } from "./limits"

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

  it("põe o zero no começo quando ele proíbe", () => {
    const options = durationOptions(KEEP_ON_PRESETS, 3600, 28800, "Não permitir", "first")
    expect(options[0]).toEqual({ value: "0", label: "Não permitir" })
    expect(options.at(-1)?.label).toBe("7 dias")
  })
})

it("resume o que há na instalação", () => {
  expect(usageText({ running: 1, suspended: 0, scheduled: 0, held: 0 })).toBe("Agora: 1 ligada e 0 suspensas.")
  expect(usageText({ running: 14, suspended: 32, scheduled: 3, held: 1 })).toBe(
    "Agora: 14 ligadas e 32 suspensas, 3 com data para serem apagadas. A limpeza não apaga 1 suspensa com trabalho não enviado ou não conferido."
  )
})

describe("effectTexts", () => {
  const none = { suspended: 0, deleted: 0, silent: 0, held: 0, overRunning: 0, resized: 0 }

  it("não diz nada quando nada muda", () => expect(effectTexts(none, { runningPerUser: 0 })).toEqual([]))

  it("diz cada consequência, no plural certo", () => {
    expect(
      effectTexts({ suspended: 2, deleted: 12, silent: 5, held: 3, overRunning: 2, resized: 4 }, { runningPerUser: 3 })
    ).toEqual([
      "12 sandboxes seriam apagadas em 7 dias, com aviso ao dono.",
      "5 sandboxes de tarefas concluídas, com tudo enviado, saem em até 7 dias, sem aviso, no prazo que já valia.",
      "3 sandboxes passariam do prazo, mas não seriam apagadas: há trabalho não enviado ou não conferido.",
      "2 sandboxes sem uso seriam suspensas em até um minuto.",
      "2 pessoas já têm mais de 3 ligadas. Nada é desligado, mas elas não ligam outra até baixar do limite.",
      "4 sandboxes mudariam de tamanho ao serem retomadas.",
    ])
    expect(
      effectTexts({ suspended: 1, deleted: 1, silent: 1, held: 1, overRunning: 1, resized: 1 }, { runningPerUser: 1 })
    ).toEqual([
      "1 sandbox seria apagada em 7 dias, com aviso ao dono.",
      "1 sandbox de tarefa concluída, com tudo enviado, sai em até 7 dias, sem aviso, no prazo que já valia.",
      "1 sandbox passaria do prazo, mas não seria apagada: há trabalho não enviado ou não conferido.",
      "1 sandbox sem uso seria suspensa em até um minuto.",
      "1 pessoa já tem mais de 1 ligada. Nada é desligado, mas ela não liga outra até baixar do limite.",
      "1 sandbox mudaria de tamanho ao ser retomada.",
    ])
  })
})
