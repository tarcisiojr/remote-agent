import { describe, expect, it } from "vitest"

import type { ChatChannel } from "./api/types"
import { chatHealth } from "./chat"

const now = new Date("2026-01-10T12:00:00Z")
const channel: ChatChannel = {
  service: "slack",
  name: "Slack",
  configured: true,
  enabled: true,
  app: "agentes",
  endpoint: "https://agentes.example.com/api/hooks/chat/slack",
  people: 2,
}

describe("saúde do canal de chat", () => {
  it("diz o que falta para funcionar", () => {
    expect(chatHealth({ ...channel, configured: false, enabled: false }, now).health).toBe("off")
    expect(chatHealth({ ...channel, enabled: false }, now).health).toBe("paused")
    const waiting = chatHealth(channel, now)
    expect(waiting.health).toBe("waiting")
    expect(waiting.help).toContain("Cadastre o endereço no Slack")
  })

  it("mostra a falha até um envio dar certo depois dela", () => {
    const failed = { ...channel, failedAt: "2026-01-10T11:56:00Z", failure: "o Slack não respondeu" }
    expect(chatHealth(failed, now)).toEqual({
      health: "failing",
      text: "Falhando",
      help: "há 4 min: o Slack não respondeu.",
    })
    const back = { ...failed, sentAt: "2026-01-10T11:58:00Z", receivedAt: "2026-01-10T11:57:00Z" }
    expect(chatHealth(back, now)).toEqual({
      health: "ok",
      text: "Funcionando",
      help: "Última mensagem recebida há 3 min, última enviada há 2 min.",
    })
    expect(chatHealth({ ...channel, receivedAt: back.receivedAt }, now).help).toBe("Última mensagem recebida há 3 min.")
  })
})
