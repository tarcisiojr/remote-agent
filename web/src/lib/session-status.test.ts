import { describe, expect, it } from "vitest"

import {
  ACTIVE_WINDOW_MS,
  formatRelative,
  hasUnseenOutput,
  sessionKey,
  sessionStatus,
  STALE_AFTER_MS,
} from "./session-status"

const now = new Date("2026-12-19T12:00:00Z")
const ago = (ms: number) => new Date(now.getTime() - ms)

describe("sessionStatus", () => {
  it("classifica pela idade da última atividade", () => {
    expect(sessionStatus(ago(0), now)).toBe("active")
    expect(sessionStatus(ago(ACTIVE_WINDOW_MS), now)).toBe("active")
    expect(sessionStatus(ago(ACTIVE_WINDOW_MS + 1), now)).toBe("idle")
    expect(sessionStatus(ago(STALE_AFTER_MS), now)).toBe("stale")
  })
})

describe("hasUnseenOutput", () => {
  it("só marca saída nova depois de a sessão ter sido vista alguma vez", () => {
    expect(hasUnseenOutput(ago(0), undefined)).toBe(false)
    expect(hasUnseenOutput(ago(0), ago(1000))).toBe(true)
    expect(hasUnseenOutput(ago(1000), ago(0))).toBe(false)
  })
})

describe("formatRelative", () => {
  it.each([
    [0, "agora"],
    [-5000, "agora"],
    [12_000, "há 12 s"],
    [4 * 60_000, "há 4 min"],
    [2 * 3_600_000, "há 2 h"],
    [3 * 86_400_000, "há 3 d"],
  ])("%i ms atrás → %s", (ms, text) => {
    expect(formatRelative(ago(ms), now)).toBe(text)
  })
})

describe("sessionKey", () => {
  it("combina sandbox e nome", () => {
    expect(sessionKey("sbx-api", "fix-auth")).toBe("sbx-api/fix-auth")
  })
})
