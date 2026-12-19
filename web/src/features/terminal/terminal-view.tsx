import { useEffect, useImperativeHandle, useRef, useState, type Ref } from "react"
import { FitAddon } from "@xterm/addon-fit"
import { Terminal } from "@xterm/xterm"
import "@xterm/xterm/css/xterm.css"
import { RotateCwIcon, TerminalSquareIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { CLOSE_NORMAL, CLOSE_TRY_AGAIN_LATER, reconnectDelay } from "@/lib/terminal-protocol"
import type { TerminalTransport, TransportFactory } from "@/lib/terminal-transport"
import { readTerminalTheme } from "./terminal-theme"

/** O que o componente pai pode fazer com o terminal. */
export interface TerminalHandle {
  focus(): void
  /** Digita texto no terminal como se o dev tivesse digitado. */
  type(text: string): void
}

type ConnectionState =
  | { kind: "connecting" }
  | { kind: "open" }
  | { kind: "reconnecting"; seconds: number }
  | { kind: "ended" }

const FONT = '"Geist Mono Variable", ui-monospace, monospace'

interface TerminalViewProps {
  sandboxId: string
  session: string
  transportFactory: TransportFactory
  ref?: Ref<TerminalHandle>
}

/** Terminal de uma sessão, com reconexão automática e ajuste ao tamanho da área. */
export function TerminalView({ sandboxId, session, transportFactory, ref }: TerminalViewProps) {
  const containerRef = useRef<HTMLDivElement>(null)
  const termRef = useRef<Terminal | null>(null)
  const transportRef = useRef<TerminalTransport | null>(null)
  const [state, setState] = useState<ConnectionState>({ kind: "connecting" })
  const [generation, setGeneration] = useState(0)

  useImperativeHandle(ref, () => ({
    focus: () => termRef.current?.focus(),
    type: (text) => {
      transportRef.current?.send(text)
      termRef.current?.focus()
    },
  }))

  useEffect(() => {
    const container = containerRef.current
    if (!container) {
      return
    }
    let disposed = false
    let attempt = 0
    let retryTimer: number | undefined
    let countdown: number | undefined
    const term = new Terminal({
      fontFamily: FONT,
      fontSize: 13,
      lineHeight: 1.15,
      cursorBlink: true,
      scrollback: 5000,
      macOptionIsMeta: true,
      // Garante leitura se o tema da empresa clarear o fundo do terminal.
      minimumContrastRatio: 4.5,
      theme: readTerminalTheme(),
    })
    const fit = new FitAddon()
    term.loadAddon(fit)
    termRef.current = term

    const connect = () => {
      setState({ kind: "connecting" })
      transportRef.current = transportFactory(
        { sandboxId, session, cols: term.cols, rows: term.rows },
        {
          onOpen: () => {
            attempt = 0
            setState({ kind: "open" })
          },
          onOutput: (data) => term.write(data),
          onClose: (code) => {
            if (disposed) {
              return
            }
            if (code === CLOSE_NORMAL) {
              setState({ kind: "ended" })
              return
            }
            scheduleReconnect(code === CLOSE_TRY_AGAIN_LATER ? attempt + 1 : attempt)
          },
        }
      )
    }

    const scheduleReconnect = (nextAttempt: number) => {
      const delay = reconnectDelay(nextAttempt)
      attempt = nextAttempt + 1
      let seconds = Math.ceil(delay / 1000)
      setState({ kind: "reconnecting", seconds })
      countdown = window.setInterval(() => {
        seconds = Math.max(1, seconds - 1)
        setState({ kind: "reconnecting", seconds })
      }, 1000)
      retryTimer = window.setTimeout(() => {
        window.clearInterval(countdown)
        connect()
      }, delay)
    }

    const resizeObserver = new ResizeObserver(() => {
      if (container.clientWidth > 0 && container.clientHeight > 0) {
        fit.fit()
      }
    })
    const themeObserver = new MutationObserver(() => {
      term.options.theme = readTerminalTheme()
    })

    // A fonte precisa estar carregada antes de medir as células do terminal.
    void document.fonts.load(`13px ${FONT}`).finally(() => {
      if (disposed) {
        return
      }
      term.open(container)
      fit.fit()
      term.onData((data) => transportRef.current?.send(data))
      term.onResize(({ cols, rows }) => transportRef.current?.resize(cols, rows))
      resizeObserver.observe(container)
      themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] })
      connect()
      term.focus()
    })

    return () => {
      disposed = true
      window.clearTimeout(retryTimer)
      window.clearInterval(countdown)
      resizeObserver.disconnect()
      themeObserver.disconnect()
      transportRef.current?.close()
      transportRef.current = null
      termRef.current = null
      term.dispose()
    }
  }, [sandboxId, session, transportFactory, generation])

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <ConnectionStrip state={state} onReconnect={() => setGeneration((g) => g + 1)} />
      <div className="min-h-0 flex-1 bg-terminal px-3 py-2">
        <div ref={containerRef} className="size-full" />
      </div>
    </div>
  )
}

function ConnectionStrip({ state, onReconnect }: { state: ConnectionState; onReconnect: () => void }) {
  if (state.kind === "open") {
    return null
  }
  return (
    <div role="status" className="flex items-center gap-2 border-b border-border px-4 py-1.5 text-xs text-muted-foreground">
      {state.kind === "connecting" && (
        <>
          <Spinner />
          Conectando ao terminal…
        </>
      )}
      {state.kind === "reconnecting" && (
        <>
          <Spinner />
          Conexão perdida. Tentando de novo em {state.seconds} s.
          <Button size="xs" variant="ghost" onClick={onReconnect}>
            <RotateCwIcon data-icon="inline-start" />
            Reconectar agora
          </Button>
        </>
      )}
      {state.kind === "ended" && (
        <>
          <TerminalSquareIcon aria-hidden className="size-3.5" />
          O terminal foi fechado.
          <Button size="xs" variant="ghost" onClick={onReconnect}>
            <RotateCwIcon data-icon="inline-start" />
            Abrir de novo
          </Button>
        </>
      )}
    </div>
  )
}
