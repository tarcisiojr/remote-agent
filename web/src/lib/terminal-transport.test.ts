import { describe, expect, it, vi } from "vitest"

import { createDemoTransport, createWebSocketTransport, type TransportHandlers } from "./terminal-transport"

class FakeWebSocket {
  static OPEN = 1
  static instances: FakeWebSocket[] = []
  readyState = 0
  binaryType = "blob"
  sent: unknown[] = []
  closedWith: number | undefined
  onopen: (() => void) | null = null
  onmessage: ((e: { data: ArrayBuffer | string }) => void) | null = null
  onclose: ((e: { code: number; reason: string }) => void) | null = null
  readonly url: string
  constructor(url: string) {
    this.url = url
    FakeWebSocket.instances.push(this)
  }
  send(data: unknown) {
    this.sent.push(data)
  }
  close(code: number) {
    this.closedWith = code
  }
}

const handlers = () => ({
  onOpen: vi.fn<TransportHandlers["onOpen"]>(),
  onOutput: vi.fn<TransportHandlers["onOutput"]>(),
  onClose: vi.fn<TransportHandlers["onClose"]>(),
})

const target = { sandboxId: "sbx-api", session: "fix-auth", cols: 80, rows: 24 }

describe("createWebSocketTransport", () => {
  it("conecta na URL da sessão e repassa eventos", () => {
    const h = handlers()
    const t = createWebSocketTransport(target, h, { protocol: "http:", host: "x" }, FakeWebSocket as unknown as typeof WebSocket)
    const ws = FakeWebSocket.instances.at(-1)!
    expect(ws.url).toBe("ws://x/api/v1/sandboxes/sbx-api/sessions/fix-auth/terminal?cols=80&rows=24")
    expect(ws.binaryType).toBe("arraybuffer")

    t.send("ignorado antes de abrir")
    expect(ws.sent).toEqual([])

    ws.readyState = FakeWebSocket.OPEN
    ws.onopen?.()
    expect(h.onOpen).toHaveBeenCalled()

    t.send("ls\r")
    t.resize(100, 30)
    // O TextEncoder do jsdom cria arrays de outro "realm": compara o conteúdo.
    expect(ArrayBuffer.isView(ws.sent[0])).toBe(true)
    expect(new TextDecoder().decode(ws.sent[0] as Uint8Array)).toBe("ls\r")
    expect(ws.sent[1]).toBe('{"type":"resize","cols":100,"rows":30}')

    ws.onmessage?.({ data: new Uint8Array([104, 105]).buffer })
    ws.onmessage?.({ data: "texto" })
    expect(h.onOutput).toHaveBeenNthCalledWith(1, new Uint8Array([104, 105]))
    expect(h.onOutput).toHaveBeenNthCalledWith(2, "texto")

    ws.onclose?.({ code: 1013, reason: "tarde" })
    expect(h.onClose).toHaveBeenCalledWith(1013, "tarde")

    t.close()
    expect(ws.closedWith).toBe(1000)
    expect(ws.onclose).toBeNull()
  })
})

describe("createDemoTransport", () => {
  it("abre, ecoa a entrada e para de responder depois de fechar", async () => {
    const h = handlers()
    const t = createDemoTransport(target, h)
    await Promise.resolve()
    expect(h.onOpen).toHaveBeenCalled()
    expect(String(h.onOutput.mock.calls[0][0])).toContain("Modo demonstração")

    t.send("a")
    t.send("\r")
    t.resize(1, 1)
    expect(h.onOutput).toHaveBeenCalledWith("a")
    expect(h.onOutput).toHaveBeenCalledWith("\r\n$ ")

    t.close()
    t.send("b")
    expect(h.onOutput).not.toHaveBeenCalledWith("b")
  })

  it("não abre se fechado antes do primeiro ciclo", async () => {
    const h = handlers()
    createDemoTransport(target, h).close()
    await Promise.resolve()
    expect(h.onOpen).not.toHaveBeenCalled()
  })
})
