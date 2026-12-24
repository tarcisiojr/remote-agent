import { useEffect, useId, useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Terminal } from "@xterm/xterm"
import "@xterm/xterm/css/xterm.css"
import { PauseIcon, PlayIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Label } from "@/components/ui/label"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { fitTerminal } from "@/features/sharing/fit-font"
import { TERMINAL_FONT, terminalOptions } from "@/features/terminal/terminal-options"
import { readTerminalTheme } from "@/features/terminal/terminal-theme"
import { api } from "@/lib/api"
import { parseCast, type Cast } from "@/lib/cast"
import { queryKeys } from "@/lib/query-keys"
import { clockText } from "@/lib/recordings"
import { LoadError } from "../settings/load-error"
import { Playback, type PlaybackState } from "./playback"

const SPEEDS = [0.5, 1, 2, 4, 8].map((n) => ({ value: String(n), label: `${String(n).replace(".", ",")}×` }))
/** Quanto as setas andam, em segundos. */
const STEP = 5

/** Toca uma gravação: pausar, ir a um ponto, mudar a velocidade e pular o tempo parado. */
export function RecordingPlayer({ id }: { id: string }) {
  const { data, error, refetch } = useQuery({
    queryKey: queryKeys.recordingContent(id),
    queryFn: async () => parseCast(await api.getRecordingContent(id)),
    // Cada leitura fica na auditoria: voltar à janela não é abrir de novo. E o conteúdo não fica guardado.
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  })
  if (error) {
    return <LoadError what="a gravação" error={error} onRetry={() => void refetch()} />
  }
  return data ? <Player cast={data} /> : <Skeleton className="h-96 w-full" />
}

function Player({ cast }: { cast: Cast }) {
  const id = useId()
  const area = useRef<HTMLDivElement>(null)
  const host = useRef<HTMLDivElement>(null)
  const playback = useRef<Playback>(null)
  const [state, setState] = useState<PlaybackState>({ playing: false, position: 0, duration: 0, seeking: true })
  const [speed, setSpeed] = useState("1")
  const [skipIdle, setSkipIdle] = useState(true)
  const { playing, position, duration, seeking } = state

  useEffect(() => {
    const [outer, inner] = [area.current, host.current]
    if (!outer || !inner) return
    const term = new Terminal({
      ...terminalOptions(false, readTerminalTheme()),
      cursorBlink: false,
      disableStdin: true,
      scrollback: 0,
      // A gravação já chega sem links; se um passar, não abre nada.
      linkHandler: { activate: () => {} },
    })
    term.attachCustomKeyEventHandler(() => false)
    const fit = () => fitTerminal(term, outer, inner)
    const resize = new ResizeObserver(fit)
    const theme = new MutationObserver(() => (term.options.theme = readTerminalTheme()))
    let closed = false
    void document.fonts.load(`13px ${TERMINAL_FONT}`).finally(() => {
      if (closed) return
      term.open(inner)
      if (term.textarea) term.textarea.tabIndex = -1 // o foco é da área, que rola
      playback.current = new Playback(
        cast,
        {
          reset: () => term.reset(),
          resize: (cols, rows) => {
            term.resize(cols, rows)
            fit()
          },
          write: (data, done) => term.write(data, done),
        },
        setState
      )
      resize.observe(outer)
      theme.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] })
    })
    return () => {
      closed = true
      playback.current?.close()
      playback.current = null
      resize.disconnect()
      theme.disconnect()
      term.dispose()
    }
  }, [cast])

  useEffect(() => {
    if (!playing) return
    let frame = requestAnimationFrame(function step(now) {
      playback.current?.tick(now)
      frame = requestAnimationFrame(step)
    })
    return () => cancelAnimationFrame(frame)
  }, [playing])

  const ended = duration > 0 && position >= duration
  return (
    <div className="flex flex-col gap-3">
      <div
        ref={area}
        role="region"
        aria-label="Tela gravada"
        tabIndex={0}
        className="h-[min(32rem,60svh)] overflow-auto rounded-md bg-terminal px-3 py-2 outline-hidden focus-visible:ring-2 focus-visible:ring-ring"
      >
        <div ref={host} className="w-max" />
      </div>
      <div className="flex items-center gap-3">
        <Button
          size="icon-sm"
          className="pointer-coarse:size-11"
          aria-label={playing ? "Pausar" : ended ? "Tocar de novo" : "Tocar"}
          title={playing ? "Pausar" : ended ? "Tocar de novo" : "Tocar"}
          onClick={() => (playing ? playback.current?.pause() : playback.current?.play())}
        >
          {playing ? <PauseIcon /> : <PlayIcon />}
        </Button>
        <input
          type="range"
          aria-label="Posição na gravação"
          aria-valuetext={`${clockText(position)} de ${clockText(duration)}`}
          aria-busy={seeking}
          min={0}
          max={duration}
          step="any"
          value={position}
          className="h-8 min-w-0 flex-1 cursor-pointer rounded-sm accent-primary outline-hidden focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:h-11"
          onChange={(e) => playback.current?.seek(Number(e.target.value))}
          onKeyDown={(e) => {
            const by = { ArrowRight: STEP, ArrowUp: STEP, ArrowLeft: -STEP, ArrowDown: -STEP }[e.key]
            if (by) {
              e.preventDefault()
              playback.current?.seek(position + by)
            }
          }}
        />
        <span aria-hidden className="shrink-0 text-xs text-muted-foreground tabular-nums">
          {clockText(position)} / {clockText(duration)}
        </span>
      </div>
      <div className="flex flex-wrap items-center gap-x-6 gap-y-2 text-sm">
        <div className="flex items-center gap-2">
          <Label htmlFor={`${id}-speed`} className="font-normal">
            Velocidade
          </Label>
          <div className="w-20">
            <OptionSelect
              id={`${id}-speed`}
              options={SPEEDS}
              value={speed}
              onChange={(value) => {
                setSpeed(value)
                if (playback.current) playback.current.speed = Number(value)
              }}
            />
          </div>
        </div>
        <Label htmlFor={`${id}-idle`} className="font-normal pointer-coarse:min-h-11">
          <Switch
            id={`${id}-idle`}
            checked={skipIdle}
            onCheckedChange={(on) => {
              setSkipIdle(on)
              playback.current?.setSkipIdle(on)
            }}
          />
          Pular o tempo parado
        </Label>
      </div>
    </div>
  )
}

export default RecordingPlayer
