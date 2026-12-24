import { useCallback, useEffect, useImperativeHandle, useRef, useState, type Ref } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { Terminal } from "@xterm/xterm"
import "@xterm/xterm/css/xterm.css"
import { VideoIcon, EyeIcon, EyeOffIcon, KeyboardIcon } from "lucide-react"

import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Spinner } from "@/components/ui/spinner"
import { TERMINAL_FONT, terminalOptions } from "@/features/terminal/terminal-options"
import { readTerminalTheme } from "@/features/terminal/terminal-theme"
import { TouchControls } from "@/features/terminal/touch-controls"
import type { TerminalHandle } from "@/features/terminal/terminal-view"
import { useIsTouch } from "@/hooks/use-touch"
import { api, type SharedSession } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { untilText } from "@/lib/sharing"
import { findLinks, recentUrls } from "@/lib/terminal-links"
import { toastError } from "@/lib/toast-error"
import {
  CLOSE_ACCESS_ENDED,
  CLOSE_CONTROL_ENDED,
  CLOSE_FULL,
  CLOSE_SESSION_ENDED,
  CLOSE_UNSUPPORTED,
  ENTER_DELAY_MS,
  reconnectDelay,
} from "@/lib/terminal-protocol"
import type { DriveFactory, WatchFactory, WatchHandlers } from "@/lib/terminal-transport"
import { fitTerminal } from "./fit-font"
import { SharedParts } from "./shared-parts"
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
  drive: DriveFactory
  onLeave: () => void
}

/** A tela de outra pessoa, ao vivo: só para ver ou, se ela deixar, também para digitar. */
export function WatchView({ shareId, now, connect, drive, onLeave }: WatchViewProps) {
  const received = useSharedSessions({ watching: true })
  const share = received.data?.find((s) => s.id === shareId)
  const [state, setState] = useState<State>({ kind: "connecting" })
  const [driving, setDriving] = useState(false)
  const [recorded, setRecorded] = useState(false)
  const terminal = useRef<TerminalHandle>(null)
  const touch = useIsTouch()
  // O convite some da lista quando acaba; quem mandava a sessão continua no texto.
  const [last, setLast] = useState<SharedSession>()
  if (share && share !== last) {
    setLast(share)
  }
  const turn = useCallback((on: boolean) => {
    setState({ kind: "connecting" })
    setDriving(on)
  }, [])
  const onControlEnded = useCallback(
    (reason: string) => {
      turn(false)
      toast.info("Você não está mais no controle", { description: `${reason} Você continua vendo a sessão.` })
    },
    [turn]
  )
  const giveBack = useMutation({
    mutationFn: () => api.returnControl(shareId),
    // Falhou com a tela aberta: ela diz por que o controle acabou, se acabou.
    onError: toastError("Não foi possível devolver o controle"),
  })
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
        {driving || last?.controlUntil ? (
          <KeyboardIcon aria-hidden className="size-4 shrink-0 text-primary" />
        ) : (
          <EyeIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
        )}
        <p className="min-w-52 flex-1 text-pretty">{stripText(last, driving, now)}</p>
        {/* Sempre na página: o leitor de tela anuncia quando o texto chega. */}
        <p role="status" className="flex items-center gap-1.5 font-medium">
          {recorded && (
            <>
              <VideoIcon aria-hidden className="size-4 shrink-0 text-destructive" />
              {last ? `${last.ownerName} está gravando esta sessão` : "Esta sessão está sendo gravada"}
            </>
          )}
        </p>
        <p role="status" className="flex items-center gap-2 text-xs text-muted-foreground">
          {state.kind !== "open" && (
            <>
              <Spinner aria-hidden />
              {state.kind === "connecting" ? "Conectando…" : "A conexão caiu. Tentando de novo…"}
            </>
          )}
        </p>
        <div className="flex flex-wrap items-center gap-2 empty:hidden">
          {last && <SharedParts share={last} now={now} />}
          {driving ? (
            <Button
              key="return" // outro botão: o foco de "Assumir" não passa para ele
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={giveBack.isPending}
              onClick={() => giveBack.mutate()}
            >
              Devolver o controle
            </Button>
          ) : (
            last?.controlUntil && (
              <Button key="take" size="sm" className="pointer-coarse:h-11" onClick={() => turn(true)}>
                Assumir o controle
              </Button>
            )
          )}
        </div>
      </div>
      <Screen
        key={driving ? "drive" : "watch"}
        ref={terminal}
        shareId={shareId}
        connect={connect}
        drive={driving ? drive : undefined}
        onState={setState}
        onRecording={setRecorded}
        onControlEnded={onControlEnded}
      />
      {driving && touch && <TouchControls terminal={terminal} />}
      {!driving && last?.canSuggest && <SuggestField shareId={shareId} owner={last.ownerName} now={now} />}
    </div>
  )
}

function stripText(share: SharedSession | undefined, driving: boolean, now: Date): string {
  if (!share) {
    return "Você está acompanhando a sessão de outra pessoa. Só leitura."
  }
  const { ownerName, controlUntil, canSuggest, expiresAt } = share
  if (driving) {
    const until = controlUntil ? ` até ${untilText(controlUntil, now)}` : ""
    return `Você está digitando na sessão de ${ownerName}${until}. O que você fizer sai com as contas de ${ownerName}.`
  }
  if (controlUntil) {
    return `${ownerName} deixou você digitar nesta sessão até ${untilText(controlUntil, now)}.`
  }
  return `Você está acompanhando a sessão de ${ownerName}. ${canSuggest ? "Pode ver e sugerir" : "Só leitura"}, até ${untilText(expiresAt, now)}.`
}

function Screen({
  shareId,
  connect,
  drive,
  onState,
  onRecording,
  onControlEnded,
  ref,
}: {
  shareId: string
  connect: WatchFactory
  /** Presente, a pessoa digita. */
  drive?: DriveFactory
  onState: (state: State) => void
  onRecording: (on: boolean) => void
  onControlEnded: (reason: string) => void
  ref: Ref<TerminalHandle>
}) {
  const areaRef = useRef<HTMLDivElement>(null)
  const hostRef = useRef<HTMLDivElement>(null)
  const termRef = useRef<Terminal | null>(null)
  const sendRef = useRef<(data: string) => boolean>(() => false)
  const queryClient = useQueryClient()

  useImperativeHandle(ref, () => ({
    focus: () => termRef.current?.focus(),
    type: (text) => void sendRef.current(text),
    paste: (text) => termRef.current?.paste(text),
    submit: (text) => {
      const send = sendRef.current
      if (!send("")) {
        return false
      }
      termRef.current?.paste(text)
      window.setTimeout(() => send("\r"), ENTER_DELAY_MS)
      return true
    },
    key: (data) => void sendRef.current(data),
    links: () => {
      const buffer = termRef.current?.buffer.active
      const rows = Array.from(
        { length: termRef.current?.rows ?? 0 },
        (_, i) => buffer?.getLine(i)?.translateToString(true) ?? ""
      )
      return recentUrls(findLinks(rows, termRef.current?.cols ?? 0))
    },
  }))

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
      cursorBlink: !!drive,
      disableStdin: !drive,
      scrollback: 0,
    })
    termRef.current = term
    if (drive) {
      term.onData((data) => void sendRef.current(data))
    } else {
      // Nenhuma tecla é do terminal: Tab sai dele, e as setas rolam a área.
      term.attachCustomKeyEventHandler(() => false)
    }

    const fit = () => fitTerminal(term, area, host)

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
      let recorded = false
      const handlers: WatchHandlers = {
        onSize: ({ cols, rows }) => {
          term.resize(cols, rows)
          fit()
        },
        onRecording: (on) => {
          recorded = on
          onRecording(on)
        },
        onOutput: (data) => {
          if (first) {
            first = false
            attempt = 0
            term.reset() // a tela inteira vem de novo a cada conexão
            onState({ kind: "open" })
            onRecording(recorded) // o servidor avisa antes da primeira tela
          }
          term.write(data)
        },
        onClose: (code, reason) => {
          if (disposed) {
            return
          }
          sendRef.current = () => false
          if (code === CLOSE_CONTROL_ENDED) {
            onControlEnded(reason)
            void queryClient.invalidateQueries({ queryKey: queryKeys.sharedSessions })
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
      }
      if (!drive) {
        close = connect(shareId, handlers)
        return
      }
      const transport = drive(shareId, handlers)
      sendRef.current = transport.send
      close = transport.close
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
      if (!drive && term.textarea) {
        term.textarea.tabIndex = -1 // o foco é da área, que rola
      }
      // O xterm só desenha o cursor do dono depois de ter tido o foco uma vez.
      if (!window.matchMedia("(pointer: coarse)").matches) {
        const before = document.activeElement
        term.focus()
        if (!drive) {
          term.blur()
        }
        if (!drive && before instanceof HTMLElement) {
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
      termRef.current = null
      sendRef.current = () => false
      term.dispose()
    }
  }, [shareId, connect, drive, onState, onRecording, onControlEnded, queryClient])

  return (
    <div
      ref={areaRef}
      role="region"
      aria-label={drive ? "Terminal da sessão, no seu controle" : "Tela da sessão, só para ver"}
      tabIndex={drive ? undefined : 0}
      className="min-h-0 flex-1 overflow-auto bg-terminal px-3 py-2 outline-hidden focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset pointer-coarse:px-1.5"
    >
      <div ref={hostRef} className="w-max" />
    </div>
  )
}

export default WatchView
