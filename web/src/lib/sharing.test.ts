import { expect, it } from "vitest"

import { DAY, HOUR, MINUTE } from "./duration"
import { answerText, changeLevel, driveTimes, effectiveSharing, shareTimes, untilText, watchingText } from "./sharing"

const parts = {
  changes: { value: true, origin: "installation" },
  attachments: { value: false, origin: "installation" },
  preview: { value: false, origin: "installation" },
  chatContent: { value: false, origin: "installation" },
}
const noDrive = {
  drive: { value: false, origin: "installation" },
  driveSeconds: { value: 30 * MINUTE, origin: "installation" },
  driveIdleSeconds: { value: 5 * MINUTE, origin: "installation" },
}

it("o time desliga e encurta; o que ampliaria não conta", () => {
  expect(effectiveSharing()).toEqual({
    watch: { value: true, origin: "installation" },
    suggest: { value: true, origin: "installation" },
    handoff: { value: true, origin: "installation" },
    outsideTeam: { value: false, origin: "installation" },
    ...parts,
    ...noDrive,
    maxSeconds: { value: DAY, origin: "installation" },
  })
  expect(
    effectiveSharing({ outsideTeam: true, maxSeconds: 2 * HOUR }, { outsideTeam: false, maxSeconds: HOUR })
  ).toEqual({
    watch: { value: true, origin: "installation" },
    suggest: { value: true, origin: "installation" },
    handoff: { value: true, origin: "installation" },
    outsideTeam: { value: false, origin: "team" },
    ...parts,
    ...noDrive,
    maxSeconds: { value: HOUR, origin: "team" },
  })
  expect(effectiveSharing({ watch: false }, { watch: true, outsideTeam: true, maxSeconds: 7 * DAY })).toEqual({
    watch: { value: false, origin: "organization" },
    suggest: { value: true, origin: "installation" },
    handoff: { value: true, origin: "installation" },
    outsideTeam: { value: false, origin: "installation" },
    ...parts,
    ...noDrive,
    maxSeconds: { value: DAY, origin: "installation" },
  })
  expect(effectiveSharing({}, { watch: false }).watch).toEqual({ value: false, origin: "team" })
  expect(effectiveSharing({}, { suggest: false }).suggest).toEqual({ value: false, origin: "team" })
  expect(effectiveSharing({ preview: true }).preview).toEqual({ value: true, origin: "organization" })
  expect(effectiveSharing({ preview: true }, { preview: false }).preview).toEqual({ value: false, origin: "team" })
  expect(effectiveSharing({}, { preview: true }).preview).toEqual({ value: false, origin: "installation" })
  // O time só fecha a conversa pelo chat.
  expect(effectiveSharing({ chatContent: true }).chatContent).toEqual({ value: true, origin: "organization" })
  expect(effectiveSharing({ chatContent: true }, { chatContent: false }).chatContent).toEqual({
    value: false,
    origin: "team",
  })
  expect(effectiveSharing({}, { chatContent: true }).chatContent).toEqual({ value: false, origin: "installation" })
  expect(effectiveSharing({}, { handoff: false }).handoff).toEqual({ value: false, origin: "team" })
  expect(effectiveSharing({ handoff: false }, { handoff: true }).handoff).toEqual({
    value: false,
    origin: "organization",
  })
  expect(effectiveSharing({ suggest: false }, { suggest: true }).suggest).toEqual({
    value: false,
    origin: "organization",
  })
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

it("trocar o nível não fala de prazo: fica o do convite", () => {
  const none = { byName: true, changes: false, attachments: false }
  const share = {
    id: "shr1",
    userId: "duda",
    name: "Duda",
    email: "duda@x.com",
    watching: false,
    expiresAt: "",
    ...none,
  }
  expect(changeLevel({ ...share, level: "watch" })).toEqual({ email: "duda@x.com", level: "suggest" })
  expect(changeLevel({ ...share, level: "suggest" })).toEqual({ email: "duda@x.com", level: "watch" })
})

it.each([
  ["pending", undefined, "Esperando Ana"],
  ["refused", undefined, "Ana recusou"],
  ["expired", undefined, "Venceu sem resposta"],
  ["withdrawn", undefined, "Retirada"],
  ["accepted", "sending", "Ana aceitou. Enviando ao agente…"],
  ["accepted", "sent", "Ana aceitou, e o agente recebeu"],
  ["accepted", "unsent", "Ana aceitou. O texto está no terminal, ainda sem enviar"],
  ["accepted", "unknown", "Ana aceitou, mas não deu para confirmar se chegou ao agente"],
  ["accepted", "copied", "Ana copiou o texto"],
] as const)("conta a quem sugeriu o que houve: %s %s", (state, delivery, text) => {
  const base = { id: "s", name: "Bia", text: "x", digest: "d", createdAt: "", expiresAt: "" }
  expect(answerText({ ...base, state, delivery }, "Ana")).toBe(text)
})

it("o controle vem desligado, e o time só o fecha", () => {
  expect(effectiveSharing({}, { drive: true, driveSeconds: HOUR })).toMatchObject(noDrive)
  const open = { drive: true, driveSeconds: HOUR }
  expect(effectiveSharing(open)).toMatchObject({
    drive: { value: true, origin: "organization" },
    driveSeconds: { value: HOUR, origin: "organization" },
  })
  expect(effectiveSharing(open, { drive: false, driveSeconds: 5 * MINUTE })).toMatchObject({
    drive: { value: false, origin: "team" },
    driveSeconds: { value: 5 * MINUTE, origin: "team" },
  })
  const idle = (organization: number, team?: number) =>
    effectiveSharing({ driveIdleSeconds: organization }, { driveIdleSeconds: team }).driveIdleSeconds
  expect(idle(10 * MINUTE)).toEqual({ value: 10 * MINUTE, origin: "organization" })
  expect(idle(10 * MINUTE, 3 * MINUTE)).toEqual({ value: 3 * MINUTE, origin: "team" })
  expect(idle(3 * MINUTE, 15 * MINUTE)).toEqual({ value: 3 * MINUTE, origin: "organization" })
  expect(driveTimes(HOUR)).toMatchObject({ proposed: 15 * MINUTE })
  expect(driveTimes(5 * MINUTE)).toEqual({
    options: [{ value: String(5 * MINUTE), label: "5 minutos" }],
    proposed: 5 * MINUTE,
  })
})

it("o time desliga mudanças e anexos, e não os liga", () => {
  const { changes, attachments } = effectiveSharing({ attachments: true }, { changes: false, attachments: false })
  expect([changes, attachments]).toEqual([
    { value: false, origin: "team" },
    { value: false, origin: "team" },
  ])
  expect(effectiveSharing({}, { attachments: true }).attachments.value).toBe(false)
})
