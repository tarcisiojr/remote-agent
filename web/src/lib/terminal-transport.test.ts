import { describe, expect, it, vi } from "vitest"

import {
  createDemoTransport,
  createWebSocketTransport,
  driveByWebSocket,
  driveDemo,
  watchByWebSocket,
  watchDemo,
  type TransportHandlers,
} from "./terminal-transport"

class FakeWebSocket {
  static OPEN = 1
  static instances: FakeWebSocket[] = []
  readyState = 0
  binaryType = "blob"
  sent: unknown[] = []
  closedWith: number | undefined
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
  onInputDiscarded: vi.fn<TransportHandlers["onInputDiscarded"]>(),
  onOutput: vi.fn<TransportHandlers["onOutput"]>(),
  onClose: vi.fn<TransportHandlers["onClose"]>(),
})

const target = { sandboxId: "sbx-api", session: "fix-auth", cols: 80, rows: 24, holdInput: true }

const decode = (data: unknown) => new TextDecoder().decode(data as Uint8Array)

function open(holdInput: boolean) {
  const h = handlers()
  const t = createWebSocketTransport(
    { ...target, holdInput },
    h,
    { protocol: "http:", host: "x" },
    FakeWebSocket as unknown as typeof WebSocket
  )
  return { h, t, ws: FakeWebSocket.instances.at(-1)! }
}

describe("createWebSocketTransport", () => {
  it("diz se a última tecla ficou sem resposta quando a conexão cai", () => {
    for (const [answered, typed] of [
      [false, true],
      [true, true],
      [false, false],
    ]) {
      const { h, t, ws } = open(false)
      ws.readyState = FakeWebSocket.OPEN
      ws.onmessage?.({ data: "$ " })
      if (typed) t.send("ls")
      if (answered) ws.onmessage?.({ data: "ls" })
      ws.onclose?.({ code: 1006, reason: "" })
      expect(h.onClose).toHaveBeenCalledWith(1006, "", typed && !answered)
    }
  })

  it("só conta o que foi digitado: o terminal também envia por conta própria", () => {
    const after = (...sent: string[]) => {
      const { h, t, ws } = open(false)
      ws.onmessage?.({ data: "$ " })
      sent.forEach((data) => t.send(data))
      ws.onclose?.({ code: 1006, reason: "" })
      return h.onClose.mock.calls[0][2]
    }
    // Trocar de aba, mexer o mouse e responder ao programa.
    for (const data of [
      "\x1b[O",
      "\x1b[I",
      "\x1b[O\x1b[I",
      "\x1b[<35;10;4M",
      "\x1b[<0;10;4m",
      "\x1b[M !!",
      "\x1b[12;40R",
      "\x1b[?1;2c",
      "\x1b[>0;276;0c",
      "\x1b[0n",
      "\x1b[?2026;2$y",
      "\x1b[8;24;80t",
      "\x1b]11;rgb:0000/0000/0000\x1b\\",
      "\x1b]10;rgb:ffff/ffff/ffff\x07",
      "\x1bP1$r0m\x1b\\",
    ]) {
      expect(after(data), JSON.stringify(data)).toBe(false)
    }
    for (const data of [
      "a",
      "\r",
      "\x1b",
      "\x1b[A",
      "\x1bOP",
      "\x1b[1;5C",
      "\x1b[Z",
      "\x1b[200~oi\x1b[201~",
      "O",
      "\x1b[Ox",
    ]) {
      expect(after(data), JSON.stringify(data)).toBe(true)
    }
    expect(after("ls", "\x1b[O")).toBe(true)
  })

  it("conecta na URL da sessão e repassa eventos", () => {
    const h = handlers()
    const t = createWebSocketTransport(
      target,
      h,
      { protocol: "http:", host: "x" },
      FakeWebSocket as unknown as typeof WebSocket
    )
    const ws = FakeWebSocket.instances.at(-1)!
    expect(ws.url).toBe("ws://x/api/v1/sandboxes/sbx-api/sessions/fix-auth/terminal?cols=80&rows=24")
    expect(ws.binaryType).toBe("arraybuffer")

    t.resize(90, 20)
    ws.readyState = FakeWebSocket.OPEN
    expect(ws.sent).toEqual([])
    ws.onmessage?.({ data: "$ " })
    expect(h.onOpen).toHaveBeenCalledOnce()
    expect(h.onOutput).toHaveBeenCalledWith("$ ")
    h.onOutput.mockClear()

    expect(t.send("ls\r")).toBe(true)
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
    expect(h.onClose).toHaveBeenCalledWith(1013, "tarde", false)

    t.close()
    expect(ws.closedWith).toBe(1000)
    expect(ws.onclose).toBeNull()
  })

  it("guarda o que se digita até a primeira saída do terminal, e não só até o WebSocket abrir", () => {
    const { h, t, ws } = open(true)
    expect(t.send("o")).toBe(true)
    ws.readyState = FakeWebSocket.OPEN
    expect(t.send("i")).toBe(true)
    expect(ws.sent).toEqual([])
    expect(h.onOpen).not.toHaveBeenCalled()

    ws.onmessage?.({ data: "$ " })
    t.send("!")
    expect(ws.sent.map(decode)).toEqual(["o", "i", "!"])
    expect(h.onOpen).toHaveBeenCalledOnce()
  })

  it("na reconexão, recusa o que se digita antes de abrir", () => {
    const { h, t, ws } = open(false)
    expect(t.send("\r")).toBe(false)
    ws.readyState = FakeWebSocket.OPEN
    ws.onmessage?.({ data: "$ " })
    expect(ws.sent).toEqual([])
    expect(t.send("a")).toBe(true)
    expect(ws.sent.map(decode)).toEqual(["a"])
    expect(h.onInputDiscarded).not.toHaveBeenCalled()
  })

  it("joga fora o guardado quando a conexão cai ou a tela troca de sessão", () => {
    for (const end of ["cai", "troca"]) {
      const { t, ws } = open(true)
      t.send("sim")
      if (end === "cai") {
        ws.onclose?.({ code: 1013, reason: "" })
      } else {
        t.close()
      }
      expect(t.send("\r")).toBe(false)
      expect(ws.sent).toEqual([])
    }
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

describe("quem acompanha", () => {
  const watcher = () => ({ onSize: vi.fn(), onRecording: vi.fn(), onOutput: vi.fn(), onClose: vi.fn() })

  it("recebe a tela e o tamanho dela, e não envia nada", () => {
    const h = watcher()
    const WS = FakeWebSocket as unknown as typeof WebSocket
    const close = watchByWebSocket("shr1", h, { protocol: "https:", host: "x" }, WS)
    const ws = FakeWebSocket.instances.at(-1)!
    expect(ws.url).toBe("wss://x/api/v1/shared-sessions/shr1/terminal?notices=recording")
    ws.onmessage?.({ data: '{"type":"size","cols":100,"rows":30}' })
    ws.onmessage?.({ data: '{"type":"outra"}' })
    ws.onmessage?.({ data: "não é JSON" })
    expect(h.onRecording).not.toHaveBeenCalled()
    ws.onmessage?.({ data: '{"type":"recording","on":true}' })
    ws.onmessage?.({ data: '{"type":"recording","on":false}' })
    expect(h.onRecording.mock.calls).toEqual([[true], [false]])
    expect(h.onSize).toHaveBeenCalledExactlyOnceWith({ cols: 100, rows: 30 })
    ws.onmessage?.({ data: new TextEncoder().encode("oi").buffer })
    expect(decode(h.onOutput.mock.calls[0][0])).toBe("oi")
    ws.onclose?.({ code: 4403, reason: "acabou" })
    expect(h.onClose).toHaveBeenCalledWith(4403, "acabou")
    close()
    expect(ws.closedWith).toBe(1000)
    expect(ws.onclose).toBeNull()
    expect(ws.sent).toEqual([])
  })

  it("na demonstração, vê uma tela de exemplo", async () => {
    const h = watcher()
    const close = watchDemo("shr1", h)
    await Promise.resolve()
    expect(h.onSize).toHaveBeenCalled()
    expect(decode(h.onOutput.mock.calls[0][0])).toContain("a tela de outra pessoa")
    close()
    const closed = watcher()
    watchDemo("shr1", closed)()
    await Promise.resolve()
    expect(closed.onOutput).not.toHaveBeenCalled()
  })

  it("quem conduz só envia com a tela aberta", () => {
    const h = watcher()
    const drive = driveByWebSocket(
      "shr/1",
      h,
      { protocol: "https:", host: "ra.example.com" },
      FakeWebSocket as unknown as typeof WebSocket
    )
    const ws = FakeWebSocket.instances.at(-1)!
    expect(ws.url).toBe("wss://ra.example.com/api/v1/shared-sessions/shr%2F1/control?notices=recording")
    expect(drive.send("cedo")).toBe(false)
    ws.onmessage?.({ data: new TextEncoder().encode("$ ").buffer })
    expect(drive.send("ls")).toBe(true)
    expect(drive.send("")).toBe(true) // só pergunta se dá
    expect(ws.sent.map((d) => decode(d as Uint8Array))).toEqual(["ls"])
    ws.onclose?.({ code: 4410, reason: "O dono retomou o controle." })
    expect(h.onClose).toHaveBeenCalledWith(4410, "O dono retomou o controle.")
    expect(drive.send("tarde")).toBe(false)
    drive.close()
    expect(ws.closedWith).toBe(1000)
  })

  it("na demonstração, quem conduz vê o próprio eco", () => {
    const h = watcher()
    const drive = driveDemo("shr1", h)
    drive.send("ls")
    drive.send("\r")
    expect(h.onOutput.mock.calls.map(([d]) => decode(d))).toEqual(["ls", "\r\n$ "])
    drive.close()
    expect(drive.send("x")).toBe(false)
  })
})
