import { describe, expect, it } from "vitest"

import { createDemoApi } from "./demo-api"
import { DEMO_LIMITS, demoLifecycle, demoPolicy, type DemoKeeping } from "./demo-lifecycle"

const DAY = 86_400
const now = Date.parse("2026-12-19T12:00:00Z")
const demo = () => createDemoApi({ now: () => now, activityRate: 0 })
const sbx = (p: Partial<DemoKeeping>): DemoKeeping => ({ state: "suspended", suspendedAt: now, sessions: [], ...p })
const next = (p: Partial<DemoKeeping>, limits = DEMO_LIMITS) => demoLifecycle(sbx(p), demoPolicy(limits), now)

describe("ciclo de vida simulado", () => {
  it("diz quando e por que a sandbox será suspensa ou apagada", () => {
    expect(next({}).deleteAt).toBe(new Date(now + 30 * DAY * 1000).toISOString())
    expect(next({ suspendedAt: now - 60 * DAY * 1000 })).toMatchObject({ deleteNoticed: true })
    expect(next({ pinned: true })).toEqual({ hold: "pinned" })
    expect(next({ unsent: true }).hold).toBe("unsent")
    expect(next({}, { ...DEMO_LIMITS, keepSuspended: 0 })).toEqual({})
    expect(next({ state: "running", keepOnUntil: now + DAY * 1000 }).awake).toBe("kept")
    expect(next({ state: "running" }).suspendAt).toBeDefined()
    expect(next({ state: "running" }, { ...DEMO_LIMITS, idleSuspend: 0 })).toEqual({})
  })

  it("o time encurta e reduz, nunca amplia", () => {
    const p = demoPolicy(
      DEMO_LIMITS,
      {},
      {
        limits: { idleSuspend: 3600, keepOnMax: 0, doneKeep: 90 * DAY, sizes: ["Pequeno"] },
      }
    )
    expect(p.idleSuspend).toEqual({ value: 3600, origin: "team" })
    expect(p.keepOnMax).toEqual({ value: 0, origin: "team" })
    expect(p.doneKeep.origin).toBe("organization")
    expect(p.sizes.value.map((s) => s.name)).toEqual(["Pequeno"])
  })
})

describe("API de demonstração", () => {
  it("recusa ligar além do limite e aceita depois de suspender uma", async () => {
    const api = demo()
    await api.createSandbox({ blueprint: "auto" })
    await expect(api.resumeSandbox("sbx-antiga")).rejects.toMatchObject({
      code: "running_limit",
      sandboxes: expect.arrayContaining([{ id: "sbx-web", title: undefined }]),
    })
    await api.suspendSandbox("sbx-web")
    await expect(api.resumeSandbox("sbx-antiga")).resolves.toMatchObject({ state: "resuming" })
  })

  it("fixa até o limite, troca o tamanho e mantém ligada", async () => {
    const api = demo()
    await api.setLimits({ ...DEMO_LIMITS, pinnedPerUser: 1 })
    await api.keepSandbox("sbx-antiga", { pinned: true, size: "" })
    await api.keepSandbox("sbx-api", { keepOnSeconds: 8 * 3600 })
    await expect(api.keepSandbox("sbx-api", { pinned: true })).rejects.toMatchObject({ code: "conflict" })
    const list = await api.listSandboxes()
    expect(list.find((s) => s.id === "sbx-antiga")).toMatchObject({ pinned: true, lifecycle: { hold: "pinned" } })
    expect(list.find((s) => s.id === "sbx-api")?.lifecycle?.awake).toBe("kept")
    await api.keepSandbox("sbx-api", { keepOnSeconds: 0 })
    expect((await api.listSandboxes()).find((s) => s.id === "sbx-api")?.lifecycle?.awake).toBeUndefined()
  })

  it("mostra o uso e o efeito de uma mudança", async () => {
    const api = demo()
    const { limits, usage } = await api.getLimits()
    expect(usage).toEqual({ running: 3, suspended: 1, scheduled: 1, held: 0 })
    await expect(
      api.previewLimits({ ...limits, keepSuspended: 14 * DAY, runningPerUser: 1, sizes: [] })
    ).resolves.toEqual({ suspended: 0, deleted: 1, silent: 0, held: 0, overRunning: 1, resized: 1 })
    await expect(
      api.previewLimits({ ...limits, sizes: [{ name: " ", cpus: 1, memoryMb: 1024 }] })
    ).rejects.toMatchObject({ code: "validation_failed" })
    await expect(api.getPolicy("team-pagamentos")).resolves.toMatchObject({ idleSuspend: { origin: "organization" } })
    await expect(api.getPolicy()).resolves.toMatchObject({ runningPerUser: { value: 3 } })
    await expect(api.countDockerSandboxes()).resolves.toBe(0)
  })
})
