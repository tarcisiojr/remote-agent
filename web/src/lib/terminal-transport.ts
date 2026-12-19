import { resizeMessage, terminalUrl } from "./terminal-protocol"

/** Alvo de um terminal: a sessão e o tamanho inicial. */
export interface TerminalTarget {
  sandboxId: string
  session: string
  cols: number
  rows: number
}

/** Como o transporte avisa o componente do terminal. */
export interface TransportHandlers {
  onOpen(): void
  onOutput(data: Uint8Array | string): void
  onClose(code: number, reason: string): void
}

/** Canal bidirecional com o terminal de uma sessão. */
export interface TerminalTransport {
  send(data: string): void
  resize(cols: number, rows: number): void
  close(): void
}

export type TransportFactory = (target: TerminalTarget, handlers: TransportHandlers) => TerminalTransport

const encoder = new TextEncoder()

/** Transporte real: WebSocket com o Relay. */
export function createWebSocketTransport(
  target: TerminalTarget,
  handlers: TransportHandlers,
  location: Pick<Location, "protocol" | "host"> = window.location,
  WS: typeof WebSocket = WebSocket
): TerminalTransport {
  const ws = new WS(terminalUrl(location, target.sandboxId, target.session, target.cols, target.rows))
  ws.binaryType = "arraybuffer"
  ws.onopen = () => handlers.onOpen()
  ws.onmessage = (event: MessageEvent<ArrayBuffer | string>) => {
    handlers.onOutput(typeof event.data === "string" ? event.data : new Uint8Array(event.data))
  }
  ws.onclose = (event) => handlers.onClose(event.code, event.reason)

  const ready = () => ws.readyState === WS.OPEN
  return {
    send(data) {
      if (ready()) {
        ws.send(encoder.encode(data))
      }
    },
    resize(cols, rows) {
      if (ready()) {
        ws.send(resizeMessage(cols, rows))
      }
    },
    close() {
      ws.onclose = null
      ws.close(1000)
    },
  }
}

/** Transporte de demonstração: eco local com uma mensagem explicativa. */
export function createDemoTransport(target: TerminalTarget, handlers: TransportHandlers): TerminalTransport {
  let closed = false
  queueMicrotask(() => {
    if (closed) {
      return
    }
    handlers.onOpen()
    handlers.onOutput(
      `\x1b[2mModo demonstração: sessão ${target.session} em ${target.sandboxId}.\r\n` +
        `Nada é executado; o que você digitar é só ecoado.\x1b[0m\r\n\r\n$ `
    )
  })
  return {
    send(data) {
      if (!closed) {
        handlers.onOutput(data === "\r" ? "\r\n$ " : data)
      }
    },
    resize() {},
    close() {
      closed = true
    },
  }
}
