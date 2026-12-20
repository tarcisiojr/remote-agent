import { describe, expect, it } from "vitest"

import { settingsGroups, visibleSection } from "./sections"

describe("seções das configurações", () => {
  it("mostra o grupo da empresa só para administradores", () => {
    expect(settingsGroups(true).map((g) => g.label)).toEqual(["Sua conta", "Agentes", "Empresa"])
    expect(settingsGroups(false).map((g) => g.label)).toEqual(["Sua conta", "Agentes"])
  })

  it("mostra a senha só para contas da plataforma", () => {
    expect(visibleSection(settingsGroups(false, true), "password")).toBe("password")
    expect(visibleSection(settingsGroups(true), "password")).toBe("gitlab")
  })

  it("põe a rede no grupo da empresa", () => {
    expect(settingsGroups(true)[2].items.map((i) => i.id)).toContain("network")
    expect(visibleSection(settingsGroups(false), "network")).toBe("gitlab")
  })

  it("volta para a primeira seção quando a pedida não é visível", () => {
    expect(visibleSection(settingsGroups(true), "audit")).toBe("audit")
    expect(visibleSection(settingsGroups(false), "audit")).toBe("gitlab")
  })
})
