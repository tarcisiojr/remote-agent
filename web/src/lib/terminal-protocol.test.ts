import { describe, expect, it } from "vitest"

import {
  decodeClipboard,
  parseSize,
  quoteForShell,
  reconnectDelay,
  resizeMessage,
  terminalUrl,
} from "./terminal-protocol"

describe("terminalUrl", () => {
  it("usa ws em http e wss em https, com nomes codificados", () => {
    expect(terminalUrl({ protocol: "http:", host: "localhost:5173" }, "sbx-api", "fix-auth", 120, 40)).toBe(
      "ws://localhost:5173/api/v1/sandboxes/sbx-api/sessions/fix-auth/terminal?cols=120&rows=40"
    )
    expect(terminalUrl({ protocol: "https:", host: "agents.empresa" }, "a b", "c/d", 80, 24)).toBe(
      "wss://agents.empresa/api/v1/sandboxes/a%20b/sessions/c%2Fd/terminal?cols=80&rows=24"
    )
  })
})

describe("parseSize", () => {
  it.each([
    ['{"type":"size","cols":100,"rows":30}', { cols: 100, rows: 30 }],
    ['{"type":"size","cols":1000,"rows":1}', { cols: 1000, rows: 1 }],
    ['{"type":"size","cols":1001,"rows":30}', null],
    ['{"type":"size","cols":100,"rows":0}', null],
    ['{"type":"size","cols":-5,"rows":30}', null],
    ['{"type":"size","cols":80.5,"rows":30}', null],
    ['{"type":"size","cols":"100","rows":30}', null],
    ['{"type":"resize","cols":100,"rows":30}', null],
    ["torto", null],
  ])("%s", (message, size) => {
    expect(parseSize(message)).toEqual(size)
  })
})

describe("resizeMessage", () => {
  it("segue o formato do protocolo", () => {
    expect(JSON.parse(resizeMessage(100, 30))).toEqual({ type: "resize", cols: 100, rows: 30 })
  })
})

describe("quoteForShell", () => {
  it("protege espaços e aspas simples", () => {
    expect(quoteForShell("/home/dev/print 1.png")).toBe("'/home/dev/print 1.png'")
    expect(quoteForShell("/tmp/it's.png")).toBe(`'/tmp/it'\\''s.png'`)
  })
})

describe("reconnectDelay", () => {
  it("cresce exponencialmente até 15 s", () => {
    expect([0, 1, 2, 3, 4, 10].map(reconnectDelay)).toEqual([1000, 2000, 4000, 8000, 15000, 15000])
    expect(reconnectDelay(-1)).toBe(1000)
  })
})

describe("decodeClipboard", () => {
  it("lê o texto copiado pelo agente, com acentos", () => {
    expect(decodeClipboard("c;Y8OzZGlnbw==")).toBe("código")
  })

  it("ignora pedidos de leitura e conteúdo inválido", () => {
    expect(decodeClipboard("c;?")).toBeNull()
    expect(decodeClipboard("c;")).toBeNull()
    expect(decodeClipboard("c;%%%")).toBeNull()
  })
})
