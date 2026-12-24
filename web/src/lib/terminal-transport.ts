import { createEarlyInput } from "./early-input"
import { parseRecording, parseSize, resizeMessage, terminalUrl, watchUrl } from "./terminal-protocol"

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
  /** `unanswered`: algo foi digitado e nada voltou depois, então pode não ter chegado ao agente. */
  onClose(code: number, reason: string, unanswered: boolean): void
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

/**
 * O que o terminal envia sozinho: a mudança de foco, o mouse e as respostas ao programa (posição,
 * modos, cores, identificação). Ninguém digitou, e perdê-lo não é perder nada.
 */
const AUTOMATIC =
  // eslint-disable-next-line no-control-regex -- são as próprias sequências
  /^(?:\x1b\[[IO]|\x1b\[<[\d;]+[Mm]|\x1b\[M[^]{3}|\x1b\[\??\d+;\d+R|\x1b\[[?>][\d;]*c|\x1b\[\??\d+n|\x1b\[\??[\d;]+\$y|\x1b\[[\d;]+t|\x1b[\]P][^\x07\x1b]*(?:\x07|\x1b\\))+$/

/** Transporte real: WebSocket com o Relay. */
export function createWebSocketTransport(
  target: TerminalTarget,
  handlers: TransportHandlers,
  location: Pick<Location, "protocol" | "host"> = window.location,
  WS: typeof WebSocket = WebSocket
): TerminalTransport {
  const ws = new WS(terminalUrl(location, target.sandboxId, target.session, target.cols, target.rows))
  ws.binaryType = "arraybuffer"
  let unanswered = false
  const input = createEarlyInput((data) => {
    unanswered ||= !AUTOMATIC.test(data)
    ws.send(encoder.encode(data))
  }, handlers.onInputDiscarded)
  if (!target.holdInput) {
    input.discard()
  }

  // O WebSocket abre antes do terminal: o Relay ainda espera a sandbox, e um Enter
  // que chegue antes de o tmux assumir o terminal vira quebra de linha. A primeira
  // saída é o sinal de que ele assumiu.
  let open = false
  ws.onmessage = (event: MessageEvent<ArrayBuffer | string>) => {
    unanswered = false
    if (!open) {
      open = true
      handlers.onOpen()
      input.release()
    }
    handlers.onOutput(typeof event.data === "string" ? event.data : new Uint8Array(event.data))
  }
  ws.onclose = (event) => {
    input.discard()
    handlers.onClose(event.code, event.reason, unanswered)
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

/** Como a tela de outra pessoa chega. */
export interface WatchHandlers {
  onSize(size: { cols: number; rows: number }): void
  /** O dono começou ou parou de gravar a sessão. */
  onRecording(on: boolean): void
  onOutput(data: Uint8Array): void
  onClose(code: number, reason: string): void
}

/** Abre a tela de um convite. Devolve a função que a fecha: não há como enviar nada por ela. */
export type WatchFactory = (shareId: string, handlers: WatchHandlers) => () => void

/** A tela de quem está no controle da sessão, que também recebe teclas. */
export interface DriveTransport {
  /** Devolve false se a tela ainda não abriu ou já fechou: nada fica guardado. */
  send(data: string): boolean
  close(): void
}

export type DriveFactory = (shareId: string, handlers: WatchHandlers) => DriveTransport

/** Transporte real de quem acompanha. */
export function watchByWebSocket(
  shareId: string,
  handlers: WatchHandlers,
  location: Pick<Location, "protocol" | "host"> = window.location,
  WS: typeof WebSocket = WebSocket
): () => void {
  return openScreen(new WS(watchUrl(location, shareId, "terminal")), handlers)
}

/** Transporte real de quem conduz. */
export function driveByWebSocket(
  shareId: string,
  handlers: WatchHandlers,
  location: Pick<Location, "protocol" | "host"> = window.location,
  WS: typeof WebSocket = WebSocket
): DriveTransport {
  const ws = new WS(watchUrl(location, shareId, "control"))
  let live = false
  const close = openScreen(ws, {
    ...handlers,
    onOutput: (data) => {
      live = true // antes disso, a pessoa digitaria no escuro
      handlers.onOutput(data)
    },
    onClose: (code, reason) => {
      live = false
      handlers.onClose(code, reason)
    },
  })
  return {
    send: (data) => {
      if (live && data) {
        ws.send(encoder.encode(data))
      }
      return live
    },
    close: () => {
      live = false
      close()
    },
  }
}

function openScreen(ws: WebSocket, handlers: WatchHandlers): () => void {
  ws.binaryType = "arraybuffer"
  ws.onmessage = (event: MessageEvent<ArrayBuffer | string>) => {
    if (typeof event.data !== "string") {
      handlers.onOutput(new Uint8Array(event.data))
      return
    }
    const size = parseSize(event.data)
    if (size) {
      handlers.onSize(size)
    }
    const recorded = parseRecording(event.data)
    if (recorded !== null) {
      handlers.onRecording(recorded)
    }
  }
  ws.onclose = (event) => handlers.onClose(event.code, event.reason)
  return () => {
    ws.onclose = null
    ws.close(1000)
  }
}

/** Tela de demonstração de quem acompanha. */
export function watchDemo(_shareId: string, handlers: WatchHandlers): () => void {
  let closed = false
  queueMicrotask(() => {
    if (!closed) {
      handlers.onSize({ cols: 120, rows: 36 })
      handlers.onOutput(
        encoder.encode(
          "\x1b[2mModo demonstração: a tela de outra pessoa.\x1b[0m\r\n\r\n" +
            "$ make relatorio MES=2026-11\r\n\x1b[32m✓\x1b[0m 1.204 linhas em relatorio-2026-11.csv\r\n$ "
        )
      )
    }
  })
  return () => {
    closed = true
  }
}

/** Condução de demonstração: eco local. */
export function driveDemo(shareId: string, handlers: WatchHandlers): DriveTransport {
  let live = true
  const close = watchDemo(shareId, handlers)
  return {
    send: (data) => {
      if (live) {
        handlers.onOutput(encoder.encode(data === "\r" ? "\r\n$ " : data))
      }
      return live
    },
    close: () => {
      live = false
      close()
    },
  }
}
