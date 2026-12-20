import { describe, expect, it } from "vitest"

import { matchShortcut } from "./shortcuts"

const key = (k: string, mods: Partial<Record<"ctrlKey" | "shiftKey" | "altKey" | "metaKey", boolean>> = {}) => ({
  key: k,
  ctrlKey: true,
  shiftKey: true,
  altKey: false,
  metaKey: false,
  ...mods,
})

describe("matchShortcut", () => {
  it("reconhece os atalhos com Ctrl+Shift", () => {
    expect(matchShortcut(key("ArrowDown"))).toBe("next-session")
    expect(matchShortcut(key("ArrowUp"))).toBe("previous-session")
    expect(matchShortcut(key("O"))).toBe("overview")
    expect(matchShortcut(key("f"))).toBe("focus")
    expect(matchShortcut(key("A"))).toBe("attach")
    expect(matchShortcut(key("L"))).toBe("next-alert")
  })

  it("deixa passar teclas que pertencem ao terminal ou ao navegador", () => {
    expect(matchShortcut(key("b", { shiftKey: false }))).toBeNull() // Ctrl+B do tmux
    expect(matchShortcut(key("a", { metaKey: true }))).toBeNull()
    expect(matchShortcut(key("a", { altKey: true }))).toBeNull()
    expect(matchShortcut(key("x"))).toBeNull()
  })
})
