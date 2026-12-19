import { describe, expect, it } from "vitest"

import { createDemoApi } from "./demo-api"
import { ApiError } from "./types"

const fixedNow = () => Date.parse("2026-12-19T12:00:00Z")

describe("createDemoApi", () => {
  it("começa com duas sandboxes e quatro sessões", async () => {
    const api = createDemoApi({ now: fixedNow, activityRate: 0 })
    const list = await api.listSandboxes()
    expect(list.map((s) => s.id)).toEqual(["sbx-api", "sbx-web"])
    expect(list.flatMap((s) => s.sessions ?? []).length).toBe(4)
  })

  it("simula nova saída nas sessões ativas", async () => {
    let t = fixedNow()
    const api = createDemoApi({ now: () => t, activityRate: 1, random: () => 0 })
    const before = (await api.listSandboxes())[0].sessions![0]
    t += 5000
    const after = (await api.listSandboxes())[0].sessions![0]
    expect(after.lastActivity).not.toBe(before.lastActivity)
  })

  it("cria, recusa nome repetido e encerra sessões", async () => {
    const api = createDemoApi({ now: fixedNow, activityRate: 0 })
    await expect(api.createSession("sbx-api")).resolves.toEqual({ name: "s3" })
    await expect(api.createSession("sbx-api", "fix-auth")).rejects.toBeInstanceOf(ApiError)
    await api.killSession("sbx-api", "s3")
    const names = (await api.listSandboxes())[0].sessions!.map((s) => s.name)
    expect(names).toEqual(["fix-auth", "testes"])
  })

  it("simula anexos e recusa sandbox desconhecida", async () => {
    const api = createDemoApi({ now: fixedNow })
    await expect(api.uploadAttachment("sbx-api", new File(["x"], "a.png"))).resolves.toEqual({
      path: "/home/dev/.remote-agents/anexos/a.png",
    })
    await expect(api.killSession("nao-existe", "x")).rejects.toMatchObject({ code: "sandbox_not_found" })
  })
})
