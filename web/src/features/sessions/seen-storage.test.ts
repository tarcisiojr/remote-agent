import { describe, expect, it } from "vitest"

import { loadSeen, saveSeen } from "./seen-storage"

function memoryStorage(initial?: string) {
  const data = new Map<string, string>()
  if (initial !== undefined) {
    data.set("remote-agents:seen-sessions", initial)
  }
  return {
    getItem: (k: string) => data.get(k) ?? null,
    setItem: (k: string, v: string) => void data.set(k, v),
  }
}

describe("seen-storage", () => {
  it("salva e carrega o mapa de vistas", () => {
    const storage = memoryStorage()
    saveSeen({ "a/b": "2026-12-19T12:00:00.000Z" }, storage)
    expect(loadSeen(storage)).toEqual({ "a/b": "2026-12-19T12:00:00.000Z" })
  })

  it("ignora conteúdo corrompido ou de formato inesperado", () => {
    expect(loadSeen(memoryStorage("{não é json"))).toEqual({})
    expect(loadSeen(memoryStorage("[1,2]"))).toEqual({})
    expect(loadSeen(memoryStorage('{"a/b": 3, "c/d": "x"}'))).toEqual({ "c/d": "x" })
    expect(loadSeen(memoryStorage())).toEqual({})
  })

  it("não quebra quando o storage está bloqueado ou ausente", () => {
    const blocked = {
      getItem: () => {
        throw new Error("bloqueado")
      },
      setItem: () => {
        throw new Error("cheio")
      },
    }
    expect(loadSeen(blocked)).toEqual({})
    expect(() => saveSeen({}, blocked)).not.toThrow()
    expect(loadSeen(undefined)).toEqual({})
  })
})
