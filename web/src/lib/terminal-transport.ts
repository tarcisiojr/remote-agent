import { createEarlyInput } from "./early-input"
import { resizeMessage, terminalUrl } from "./terminal-protocol"

/** Alvo de um terminal: a sessão e o tamanho inicial. */
export interface TerminalTarget {
  sandboxId: string
  session: string
  cols: number
  rows: number
  /**
   * Guardar o que for digitado até o terminal abrir. Só na primeira conexão:
   * numa reconexão, a pessoa não vê o que mudou enquanto ficou fora.
   */
  holdInput: boolean
}

/** Como o transporte avisa o componente do terminal. */
export interface TransportHandlers {
  /** O terminal abriu: o que se digita chega ao agente. */
  onOpen(): void
  /** O que estava guardado foi jogado fora, e nada mais é aceito até abrir. */
  onInputDiscarded(): void
  onOutput(data: Uint8Array | string): void
  onClose(code: number, reason: string): void
}

/** Canal bidirecional com o terminal de uma sessão. */
export interface TerminalTransport {
  /** Envia, ou guarda até abrir. Devolve false se o texto foi descartado. */
  send(data: string): boolean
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
  const input = createEarlyInput((data) => ws.send(encoder.encode(data)), handlers.onInputDiscarded)
  if (!target.holdInput) {
    input.discard()
  }

  // O WebSocket abre antes do terminal: o Relay ainda espera a sandbox, e um Enter
  // que chegue antes de o tmux assumir o terminal vira quebra de linha. A primeira
  // saída é o sinal de que ele assumiu.
  let open = false
  ws.onmessage = (event: MessageEvent<ArrayBuffer | string>) => {
    if (!open) {
      open = true
      handlers.onOpen()
      input.release()
    }
    handlers.onOutput(typeof event.data === "string" ? event.data : new Uint8Array(event.data))
  }
  ws.onclose = (event) => {
    input.discard()
    handlers.onClose(event.code, event.reason)
  }

  return {
    send: (data) => input.add(data),
    resize(cols, rows) {
      if (ws.readyState === WS.OPEN) {
        ws.send(resizeMessage(cols, rows))
      }
    },
    close() {
      input.discard()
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
      return !closed
    },
    resize() {},
    close() {
      closed = true
    },
  }
}
