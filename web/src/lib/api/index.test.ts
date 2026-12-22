import { afterEach, describe, expect, it, vi } from "vitest"

afterEach(() => {
  vi.unstubAllEnvs()
  vi.resetModules()
})

describe("seleção da API", () => {
  it("usa o Relay por padrão", async () => {
    vi.stubEnv("VITE_DEMO", "")
    // A API real captura o fetch ao ser criada: o espião vem antes do import.
    const fetchSpy = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValue(new Response('{"results":[],"meta":{"page":{"nextCursor":null}}}', { status: 200 }))
    const mod = await import("./index")
    expect(mod.isDemo).toBe(false)
    await mod.api.listSandboxes()
    expect(fetchSpy).toHaveBeenCalledWith("/api/v1/sandboxes?_limit=200", undefined)
    fetchSpy.mockRestore()
  })

  it("usa dados de demonstração com VITE_DEMO=true", async () => {
    vi.stubEnv("VITE_DEMO", "true")
    const mod = await import("./index")
    expect(mod.isDemo).toBe(true)
    expect((await mod.api.listSandboxes()).length).toBeGreaterThan(0)
  })
})
