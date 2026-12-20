import { useEffect, useImperativeHandle, useRef, useState, type Ref } from "react"
import { FitAddon } from "@xterm/addon-fit"
import { Terminal, type ILinkProvider } from "@xterm/xterm"
import "@xterm/xterm/css/xterm.css"
import { RotateCwIcon, TerminalSquareIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { authLink, findLinks, recentUrls, type TerminalLink } from "@/lib/terminal-links"
import { CLOSE_NORMAL, CLOSE_TRY_AGAIN_LATER, decodeClipboard, reconnectDelay } from "@/lib/terminal-protocol"
import type { TerminalTransport, TransportFactory } from "@/lib/terminal-transport"
import { AuthStrip } from "./auth-strip"
import { readTerminalTheme } from "./terminal-theme"
import { attachTouchScroll } from "./touch-scroll"

/** O que o componente pai pode fazer com o terminal. */
export interface TerminalHandle {
  focus(): void
  /** Digita texto no terminal como se o dev tivesse digitado. */
  type(text: string): void
  /** Cola texto, sem que quebras de linha o enviem pela metade. */
  paste(text: string): void
  /** Cola o texto e confirma com Enter. */
  submit(text: string): void
  /** Envia uma tecla, sem mudar o foco. */
  key(data: string): void
  /** Endereços visíveis na tela. */
  links(): string[]
}

type ConnectionState =
  { kind: "connecting" } | { kind: "open" } | { kind: "reconnecting"; seconds: number } | { kind: "ended" }

const FONT = '"Geist Mono Variable", ui-monospace, monospace'

const SUBMIT_DELAY_MS = 150

const isTouch = () => window.matchMedia("(pointer: coarse)").matches

/** No toque, focar o terminal abriria o teclado virtual sem ninguém pedir. */
function focusUnlessTouch(term: Terminal | null) {
  if (!isTouch()) {
    term?.focus()
  }
}

function visibleLinks(term: Terminal): TerminalLink[] {
  const buffer = term.buffer.active
  const rows = Array.from(
    { length: term.rows },
    (_, i) => buffer.getLine(buffer.viewportY + i)?.translateToString(true) ?? ""
  )
  return findLinks(rows, term.cols)
}

/** Deixa os endereços clicáveis, inclusive os que ocupam várias linhas. */
function linkProvider(term: Terminal): ILinkProvider {
  return {
    provideLinks(line, callback) {
      const top = term.buffer.active.viewportY
      const row = line - 1 - top
      const links = visibleLinks(term).filter((l) => l.start.row <= row && row <= l.end.row)
      callback(
        links.map((l) => ({
          text: l.url,
          range: {
            start: { x: l.start.col + 1, y: l.start.row + top + 1 },
            end: { x: l.end.col + 1, y: l.end.row + top + 1 },
          },
          activate: (_event, url) => void window.open(url, "_blank", "noopener,noreferrer"),
        }))
      )
    },
  }
}

/** Rola como a roda do mouse: quem pediu os eventos dela é o agente, que tem o próprio histórico. */
function scrollTerminal(term: Terminal, lines: number, at: { x: number; y: number }) {
  if (term.modes.mouseTrackingMode !== "none") {
    const wheel = { deltaY: Math.sign(lines), deltaMode: WheelEvent.DOM_DELTA_LINE, clientX: at.x, clientY: at.y }
    for (let i = 0; i < Math.abs(lines); i++) {
      term.element?.dispatchEvent(new WheelEvent("wheel", { ...wheel, cancelable: true }))
    }
  } else if (term.buffer.active.type === "normal") {
    term.scrollLines(lines)
  }
  // Na tela alternativa sem mouse, a roda viraria setas, que mexem no que está escrito.
}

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
  const [login, setLogin] = useState<string | null>(null)
  const [generation, setGeneration] = useState(0)

  useImperativeHandle(ref, () => ({
    focus: () => termRef.current?.focus(),
    type: (text) => {
      transportRef.current?.send(text)
      focusUnlessTouch(termRef.current)
    },
    paste: (text) => termRef.current?.paste(text),
    submit: (text) => {
      termRef.current?.paste(text)
      // Junto do texto, o Enter seria lido como parte do que foi colado.
      window.setTimeout(() => transportRef.current?.send("\r"), SUBMIT_DELAY_MS)
    },
    key: (data) => transportRef.current?.send(data),
    links: () => (termRef.current ? recentUrls(visibleLinks(termRef.current)) : []),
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
      // No toque rola-se com o dedo: a faixa da barra de rolagem vira colunas.
      overviewRuler: isTouch() ? { width: 1 } : undefined,
      theme: readTerminalTheme(),
    })
    // "Copiar" dentro do agente chega como OSC 52. Ler a área de transferência
    // pelo mesmo caminho ("?") não é atendido.
    term.parser.registerOscHandler(52, (payload) => {
      const text = decodeClipboard(payload)
      if (text) {
        navigator.clipboard?.writeText(text).then(
          () => toast.success("Copiado do terminal"),
          () => toast.error("O navegador não deixou copiar do terminal")
        )
      }
      return true
    })
    term.registerLinkProvider(linkProvider(term))
    let scan: number | undefined
    term.onWriteParsed(() => {
      // O agente redesenha a tela aos pedaços: espera ela assentar.
      window.clearTimeout(scan)
      scan = window.setTimeout(() => setLogin(authLink(visibleLinks(term))), 300)
    })
    const detachTouch = attachTouchScroll(container, {
      rowHeight: () => (term.element?.querySelector(".xterm-screen")?.clientHeight ?? 0) / term.rows,
      scroll: (lines, at) => scrollTerminal(term, lines, at),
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
      focusUnlessTouch(term)
    })

    return () => {
      disposed = true
      window.clearTimeout(retryTimer)
      window.clearInterval(countdown)
      window.clearTimeout(scan)
      setLogin(null)
      detachTouch()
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
      {login && <AuthStrip url={login} />}
      <div className="min-h-0 flex-1 bg-terminal px-3 py-2 pointer-coarse:px-1.5">
        <div ref={containerRef} className="size-full touch-none" />
      </div>
    </div>
  )
}

function ConnectionStrip({ state, onReconnect }: { state: ConnectionState; onReconnect: () => void }) {
  if (state.kind === "open") {
    return null
  }
  return (
    <div
      role="status"
      className="flex items-center gap-2 border-b border-border px-4 py-1.5 text-xs text-muted-foreground"
    >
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
          <TerminalSquareIcon aria-hidden className="size-3.5" />O terminal foi fechado.
          <Button size="xs" variant="ghost" onClick={onReconnect}>
            <RotateCwIcon data-icon="inline-start" />
            Abrir de novo
          </Button>
        </>
      )}
    </div>
  )
}
