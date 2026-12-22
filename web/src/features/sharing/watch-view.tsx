import { useEffect, useRef, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { Terminal } from "@xterm/xterm"
import "@xterm/xterm/css/xterm.css"
import { EyeIcon, EyeOffIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Spinner } from "@/components/ui/spinner"
import { TERMINAL_FONT, terminalOptions } from "@/features/terminal/terminal-options"
import { readTerminalTheme } from "@/features/terminal/terminal-theme"
import { api, type SharedSession } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { untilText } from "@/lib/sharing"
import {
  CLOSE_ACCESS_ENDED,
  CLOSE_FULL,
  CLOSE_SESSION_ENDED,
  CLOSE_UNSUPPORTED,
  reconnectDelay,
} from "@/lib/terminal-protocol"
import type { WatchFactory } from "@/lib/terminal-transport"
import { fitFont } from "./fit-font"
import { SuggestField } from "./suggest-field"
import { useSharedSessions } from "./use-sharing"

type State =
  | { kind: "connecting" }
  | { kind: "open" }
  | { kind: "reconnecting" }
  | { kind: "ended"; title: string; reason: string; canRetry?: boolean }

const ENDED: Record<number, string> = {
  [CLOSE_ACCESS_ENDED]: "Seu acesso acabou",
  [CLOSE_SESSION_ENDED]: "A sessão acabou",
  [CLOSE_UNSUPPORTED]: "Esta sessão não pode ser acompanhada",
  [CLOSE_FULL]: "Não dá para abrir mais uma tela",
}
const NOT_SHARED: State = {
  kind: "ended",
  title: "Esta sessão não está compartilhada com você",
  reason: "O prazo acabou, o convite foi encerrado ou é de outra pessoa.",
}

interface WatchViewProps {
  shareId: string
  now: Date
  connect: WatchFactory
  onLeave: () => void
}

/** A tela de outra pessoa, ao vivo e só para ver. */
export function WatchView({ shareId, now, connect, onLeave }: WatchViewProps) {
  const received = useSharedSessions()
  const share = received.data?.find((s) => s.id === shareId)
  const [state, setState] = useState<State>({ kind: "connecting" })
  // O convite some da lista quando acaba; quem mandava a sessão continua no texto.
  const [last, setLast] = useState<SharedSession>()
  if (share && share !== last) {
    setLast(share)
  }
  if (state.kind === "ended") {
    return (
      <Empty className="h-full">
        <EmptyHeader role="status">
          <EmptyMedia variant="icon">
            <EyeOffIcon />
          </EmptyMedia>
          <EmptyTitle>{state.title}</EmptyTitle>
          <EmptyDescription>{state.reason}</EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          {state.canRetry && (
            <Button className="pointer-coarse:h-11" onClick={() => setState({ kind: "connecting" })}>
              Tentar de novo
            </Button>
          )}
          <Button variant="outline" className="pointer-coarse:h-11" onClick={onLeave}>
            Ir para a visão geral
          </Button>
        </EmptyContent>
      </Empty>
    )
  }
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex min-h-9 flex-wrap items-center gap-x-2 gap-y-1 border-b border-border px-4 py-1.5 text-sm">
        <EyeIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
        <p className="min-w-0 flex-1 text-pretty">
          {last
            ? `Você está acompanhando a sessão de ${last.ownerName}. ${last.canSuggest ? "Pode ver e sugerir" : "Só leitura"}, até ${untilText(last.expiresAt, now)}.`
            : "Você está acompanhando a sessão de outra pessoa. Só leitura."}
        </p>
        <p role="status" className="flex items-center gap-2 text-xs text-muted-foreground">
          {state.kind !== "open" && (
            <>
              <Spinner aria-hidden />
              {state.kind === "connecting" ? "Conectando…" : "A conexão caiu. Tentando de novo…"}
            </>
          )}
        </p>
      </div>
      <Screen shareId={shareId} connect={connect} onState={setState} />
      {last?.canSuggest && <SuggestField shareId={shareId} owner={last.ownerName} now={now} />}
    </div>
  )
}

function Screen({
  shareId,
  connect,
  onState,
}: {
  shareId: string
  connect: WatchFactory
  onState: (state: State) => void
}) {
  const areaRef = useRef<HTMLDivElement>(null)
  const hostRef = useRef<HTMLDivElement>(null)
  const queryClient = useQueryClient()

  useEffect(() => {
    const area = areaRef.current
    const host = hostRef.current
    if (!area || !host) {
      return
    }
    let disposed = false
    let attempt = 0
    let retry: number | undefined
    let close = () => {}
    const term = new Terminal({
      ...terminalOptions(false, readTerminalTheme()),
      cursorBlink: false,
      disableStdin: true,
      scrollback: 0,
    })
    // Nenhuma tecla é do terminal: Tab sai dele, e as setas rolam a área.
    term.attachCustomKeyEventHandler(() => false)

    const fit = () => {
      const screen = host.querySelector<HTMLElement>(".xterm-screen")
      const size = term.options.fontSize
      if (!screen || !size || area.clientWidth === 0) {
        return
      }
      const cell = {
        width: screen.clientWidth / term.cols / size,
        height: screen.clientHeight / term.rows / size,
      }
      const style = getComputedStyle(area)
      const next = fitFont(
        term,
        {
          width: area.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight),
          height: area.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom),
        },
        cell
      )
      if (next !== size) {
        term.options.fontSize = next
      }
    }

    const end = (state: State) => {
      onState(state)
      void queryClient.invalidateQueries({ queryKey: queryKeys.sharedSessions })
    }
    /** O navegador não conta por que não abriu: a lista de convites diz se ainda vale. */
    const reconnect = async () => {
      const list = await api.listSharedSessions().catch(() => null)
      if (disposed) {
        return
      }
      if (list && !list.some((s) => s.id === shareId)) {
        end(NOT_SHARED)
        return
      }
      open()
    }
    const open = () => {
      let first = true
      close = connect(shareId, {
        onSize: ({ cols, rows }) => {
          term.resize(cols, rows)
          fit()
        },
        onOutput: (data) => {
          if (first) {
            first = false
            attempt = 0
            term.reset() // a tela inteira vem de novo a cada conexão
            onState({ kind: "open" })
          }
          term.write(data)
        },
        onClose: (code, reason) => {
          if (disposed) {
            return
          }
          if (code in ENDED) {
            end({ kind: "ended", title: ENDED[code], reason, canRetry: code === CLOSE_FULL })
            return
          }
          onState({ kind: "reconnecting" })
          retry = window.setTimeout(() => void reconnect(), reconnectDelay(attempt))
          attempt += 1
        },
      })
    }

    const resize = new ResizeObserver(fit)
    const theme = new MutationObserver(() => {
      term.options.theme = readTerminalTheme()
    })
    void document.fonts.load(`13px ${TERMINAL_FONT}`).finally(() => {
      if (disposed) {
        return
      }
      term.open(host)
      if (term.textarea) {
        term.textarea.tabIndex = -1 // o foco é da área, que rola
      }
      // O xterm só desenha o cursor do dono depois de ter tido o foco uma vez.
      if (!window.matchMedia("(pointer: coarse)").matches) {
        const before = document.activeElement
        term.focus()
        term.blur()
        if (before instanceof HTMLElement) {
          before.focus()
        }
      }
      resize.observe(area)
      theme.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] })
      open()
    })
    return () => {
      disposed = true
      window.clearTimeout(retry)
      resize.disconnect()
      theme.disconnect()
      close()
      term.dispose()
    }
  }, [shareId, connect, onState, queryClient])

  return (
    <div
      ref={areaRef}
      role="region"
      aria-label="Tela da sessão, só para ver"
      tabIndex={0}
      className="min-h-0 flex-1 overflow-auto bg-terminal px-3 py-2 outline-hidden focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset pointer-coarse:px-1.5"
    >
      <div ref={hostRef} className="w-max" />
    </div>
  )
}

export default WatchView
