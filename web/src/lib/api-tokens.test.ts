import { describe, expect, it } from "vitest"

import { describeScopes, lastUse, scopeResources, tokenExpiry, toScopes, validityOptions } from "./api-tokens"

const now = Date.parse("2026-12-20T12:00:00Z")
const inDays = (days: number) => new Date(now + days * 86_400_000).toISOString()

describe("tokens de API", () => {
  it("oferece só o que a pessoa pode", () => {
    expect(scopeResources({ can: ["audit:read"] }).map((r) => r.id)).toEqual(["audit", "usage"])
    const dev = scopeResources({ can: ["agents:use"] }).map((r) => r.id)
    expect(dev).toContain("sandboxes")
    expect(dev).toContain("profile")
    expect(dev).not.toContain("audit")
    expect(dev).toContain("usage")
  })

  it("troca os níveis pelos escopos da API, e os escopos por palavras", () => {
    expect(toScopes({ sandboxes: "write", tasks: "read", memories: "none" })).toEqual(["sandboxes:write", "tasks:read"])
    expect(describeScopes(["sandboxes:read", "sandboxes:write", "tasks:read", "audit:read", "usage:read"])).toBe(
      "ver e alterar sandboxes; ver tarefas, auditoria, uso"
    )
    expect(toScopes({ "audit:export": "read", audit: "read" })).toEqual(["audit:export", "audit:read"])
    expect(describeScopes(["audit:read", "audit:export"])).toBe("ver auditoria; exportar a auditoria")
    expect(scopeResources({ can: ["audit:read", "audit:export"] }).map((r) => r.id)).toContain("audit:export")
    expect(describeScopes(["novo:read"])).toBe("ver novo")
  })

  it("só oferece validades que a organização aceita", () => {
    expect(validityOptions({ enabled: true, maxDays: 45, loginDays: 30 }).map((o) => o.value)).toEqual([
      "7",
      "30",
      "45",
    ])
    expect(validityOptions({ enabled: true, maxDays: 1, loginDays: 30 })).toEqual([{ value: "1", label: "1 dia" }])
  })

  it("diz quando o token está perto de vencer", () => {
    const at = (days: number, expired = false) => tokenExpiry({ expiresAt: inDays(days), expired }, now)
    expect(at(30).state).toBe("valid")
    expect(at(3.5)).toEqual({ state: "soon", text: "vence em 3 dias" })
    expect(at(1.5).text).toBe("vence em 1 dia")
    expect(at(0.5).text).toBe("vence em menos de um dia")
    expect(at(-1).state).toBe("expired")
    expect(at(5, true).state).toBe("expired")
    expect(lastUse({})).toBe("nunca usado")
    expect(lastUse({ lastUsedAt: inDays(-1) })).toBe("usado em 19/12/2026")
  })
})
