import { describe, expect, it } from "vitest"

import { ADMIN_CAN, ANA, TEAM_WEB } from "@/test/render"
import { settingsGroups, visibleSection } from "./sections"

const admin = { ...ANA, can: ADMIN_CAN }
const auditor = { ...ANA, can: ["audit:read", "usage:read"] }
const labels = (me: typeof ANA) => settingsGroups(me).map((g) => g.label)

describe("seções das configurações", () => {
  it("mostra o grupo da empresa conforme o que a pessoa pode", () => {
    expect(labels(admin)).toEqual(["Sua conta", "Agentes", "Empresa"])
    expect(labels(ANA)).toEqual(["Sua conta", "Agentes", "Empresa"])
    expect(labels(auditor)).toEqual(["Sua conta", "Empresa"])
    expect(settingsGroups(admin)[2].items.map((i) => i.id)).toContain("retention")
    expect(settingsGroups(auditor)[1].items.map((i) => i.id)).toEqual(["security", "audit", "usage"])
  })

  it("mostra o uso uma vez: na empresa para quem vê o dela, e na conta para os demais", () => {
    const where = (me: typeof ANA) =>
      settingsGroups(me).flatMap((g) => g.items.filter((i) => i.id === "usage").map(() => g.label))
    expect(where(admin)).toEqual(["Empresa"])
    expect(where(auditor)).toEqual(["Empresa"])
    expect(where(ANA)).toEqual(["Sua conta"])
  })

  it("mostra o login dos agentes só a quem opera agentes", () => {
    const has = (me: typeof ANA) => settingsGroups(me)[0].items.some((i) => i.id === "agent-logins")
    expect(has(ANA)).toBe(true)
    expect(has(auditor)).toBe(false)
  })

  it("mostra os perfis a quem lê o da organização, mesmo sem operar agentes", () => {
    const groups = settingsGroups({ ...ANA, can: ["audit:read", "organization:profile"] })
    expect(groups[1]).toEqual({ label: "Agentes", items: [{ id: "profiles", label: "Perfis e skills" }] })
  })

  it("mostra os times a quem pode ver algum, e a segurança a todos", () => {
    const member = settingsGroups({ ...ANA, teams: [TEAM_WEB] })
    expect(member[2].items).toEqual([
      { id: "teams", label: "Times" },
      { id: "security", label: "Segurança" },
    ])
    const blocked = settingsGroups({ ...ANA, teams: [{ ...TEAM_WEB, can: [] }] })
    expect(blocked[2].items).toEqual([{ id: "security", label: "Segurança" }])
  })

  it("mostra a senha só para contas da plataforma", () => {
    expect(visibleSection(settingsGroups({ ...ANA, local: true }), "password")).toBe("password")
    expect(visibleSection(settingsGroups(admin), "password")).toBe("connections")
  })

  it("volta para a primeira seção quando a pedida não é visível", () => {
    expect(visibleSection(settingsGroups(admin), "network")).toBe("network")
    expect(visibleSection(settingsGroups(ANA), "network")).toBe("connections")
    expect(visibleSection(settingsGroups(ANA), "teams")).toBe("connections")
  })
})
