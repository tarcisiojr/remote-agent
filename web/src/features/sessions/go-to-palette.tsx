import { useDeferredValue, useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from "react"
import { SearchIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog"
import { Kbd } from "@/components/ui/kbd"
import { AlertIcon } from "@/features/alerts/alert-icon"
import { useMe } from "@/features/auth/auth-gate"
import { allows } from "@/lib/permissions"
import { sandboxStatusText } from "@/lib/sandbox-state"
import { ALERT_LABEL } from "@/lib/session-alert"
import { STATUS_LABEL } from "@/lib/session-status"
import { cn } from "@/lib/utils"
import { Highlight, ReasonText } from "./highlight"
import type { SandboxView, SessionView } from "./model"
import { plural, searchEntries, searchWords, type Entry } from "./search"
import { SandboxStateIcon, StatusIcon } from "./status-icon"

/** Além disto, refinar a busca é mais rápido que rolar. */
export const MAX_SHOWN = 50

interface GoToPaletteProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  sandboxes: SandboxView[]
  onOpenSession: (session: SessionView) => void
  /** Sandbox sem sessão aberta: mostra onde ela está, sem retomar nem criar nada. */
  onShowSandbox: (sandbox: SandboxView) => void
}

/** Paleta "Ir para": procura e abre uma sessão sem tirar as mãos do teclado. */
export function GoToPalette({ open, onOpenChange, ...props }: GoToPaletteProps) {
  // Quem abre um destino decide o foco; desistir devolve o foco de onde veio.
  const chosen = useRef(false)
  useEffect(() => {
    if (open) {
      chosen.current = false
    }
  }, [open])
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        showCloseButton={false}
        finalFocus={() => !chosen.current}
        className="top-[10dvh] flex max-h-[min(32rem,80dvh)] translate-y-0 flex-col gap-0 overflow-hidden p-0 sm:max-w-xl"
      >
        <DialogTitle className="sr-only">Ir para</DialogTitle>
        <DialogDescription className="sr-only">
          Procure uma sessão ou sandbox. Setas escolhem, Enter abre e Esc fecha.
        </DialogDescription>
        <Search
          {...props}
          onChoose={(entry) => {
            chosen.current = true
            onOpenChange(false)
            if (entry.session) {
              props.onOpenSession(entry.session)
            } else {
              props.onShowSandbox(entry.sandbox)
            }
          }}
        />
      </DialogContent>
    </Dialog>
  )
}

function Search({ sandboxes, onChoose }: { sandboxes: SandboxView[]; onChoose: (entry: Entry) => void }) {
  const id = useId()
  const creates = allows(useMe(), "agents:use")
  const inputRef = useRef<HTMLInputElement>(null)
  const [text, setText] = useState("")
  const applied = useDeferredValue(text)
  const entries = useMemo(() => searchEntries(sandboxes, applied), [sandboxes, applied])
  const words = useMemo(() => searchWords(applied), [applied])
  const shown = entries.slice(0, MAX_SHOWN)
  // A escolha segue o item, e não a posição: a lista se reordena enquanto os
  // agentes trabalham, e Enter não pode abrir outra sessão. Cada texto começa no
  // primeiro resultado; se o escolhido some, nada fica escolhido.
  const [choice, setChoice] = useState<{ text: string; key: string } | null>(null)
  if (shown.length > 0 && choice?.text !== applied) {
    setChoice({ text: applied, key: shown[0].key })
  }
  const active = shown.findIndex((e) => e.key === choice?.key)
  const optionId = (index: number) => `${id}-${index}`

  const move = (delta: 1 | -1) => {
    const from = active === -1 && delta === -1 ? 0 : active
    const next = (from + delta + shown.length) % shown.length
    setChoice({ text: applied, key: shown[next].key })
    document.getElementById(optionId(next))?.scrollIntoView?.({ block: "nearest" })
  }

  const onKeyDown = (event: KeyboardEvent) => {
    // Enter durante a composição de um acento confirma o texto, não a escolha.
    if (shown.length === 0 || event.nativeEvent.isComposing) {
      return
    }
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault()
      move(event.key === "ArrowDown" ? 1 : -1)
    } else if (event.key === "Enter") {
      event.preventDefault()
      // Enter logo depois de digitar vale para o texto atual, não para a lista anterior.
      const entry = applied === text ? shown[active] : searchEntries(sandboxes, text)[0]
      if (entry) {
        onChoose(entry)
      }
    }
  }

  return (
    <>
      <div className="flex items-center gap-2 border-b border-border px-4">
        <SearchIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
        <input
          ref={inputRef}
          role="combobox"
          aria-expanded={shown.length > 0}
          aria-controls={`${id}-lista`}
          aria-activedescendant={active === -1 ? undefined : optionId(active)}
          aria-autocomplete="list"
          aria-label="Ir para sessão ou sandbox"
          placeholder="Ir para sessão ou sandbox"
          autoComplete="off"
          spellCheck={false}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={onKeyDown}
          className="h-11 w-full min-w-0 bg-transparent text-base outline-none placeholder:text-muted-foreground md:text-sm"
        />
      </div>
      <div
        id={`${id}-lista`}
        role="listbox"
        aria-label="Resultados"
        className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-1 empty:hidden"
      >
        {shown.map((entry, i) => (
          <Option
            key={entry.key}
            id={optionId(i)}
            entry={entry}
            words={words}
            active={i === active}
            onPoint={() => setChoice({ text: applied, key: entry.key })}
            onChoose={() => onChoose(entry)}
          />
        ))}
      </div>
      {entries.length === 0 && (
        <div className="flex flex-col items-start gap-2 px-4 py-4">
          <p className="text-sm text-pretty">
            {sandboxes.length === 0
              ? creates
                ? "Nenhuma sandbox ainda. Crie a primeira na barra lateral."
                : "Nenhuma sandbox para ver."
              : "Nenhuma sessão ou sandbox com essas palavras."}
          </p>
          {text && (
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              onClick={() => {
                setText("")
                inputRef.current?.focus()
              }}
            >
              Limpar busca
            </Button>
          )}
        </div>
      )}
      <div className="flex items-center justify-between gap-4 border-t border-border px-4 py-2 text-xs text-muted-foreground">
        <p role="status">
          {plural(entries.length, "resultado", "resultados")}
          {entries.length > MAX_SHOWN && `, mostrando os ${MAX_SHOWN} primeiros`}
        </p>
        <p aria-hidden className="flex items-center gap-1 pointer-coarse:hidden">
          <Kbd>↑</Kbd>
          <Kbd>↓</Kbd> escolher <Kbd className="ml-2">Enter</Kbd> abrir <Kbd className="ml-2">Esc</Kbd> fechar
        </p>
      </div>
    </>
  )
}

function Option({
  id,
  entry: { sandbox, session, reason },
  words,
  active,
  onPoint,
  onChoose,
}: {
  id: string
  entry: Entry
  words: string[]
  active: boolean
  onPoint: () => void
  onChoose: () => void
}) {
  const status = sandboxStatusText(sandbox.state, sandbox.connected, sandbox.loss)
  return (
    <div
      id={id}
      role="option"
      aria-selected={active}
      // O foco fica no campo: só o destaque muda.
      onMouseDown={(e) => e.preventDefault()}
      onMouseMove={active ? undefined : onPoint}
      onClick={onChoose}
      className={cn(
        "grid min-h-8 cursor-default grid-cols-[1rem_1fr_auto] items-center gap-x-2 rounded-md px-3 py-1.5 pointer-coarse:min-h-11",
        active && "bg-accent"
      )}
    >
      <span aria-hidden className="flex justify-center text-muted-foreground">
        {!session ? (
          <SandboxStateIcon sandbox={sandbox} />
        ) : session.alert ? (
          <AlertIcon kind={session.alert.kind} />
        ) : (
          <StatusIcon status={session.status} />
        )}
      </span>
      <span className="flex min-w-0 items-baseline gap-2">
        {session && (
          <span className="max-w-full shrink-0 truncate font-mono text-sm sm:max-w-[60%]">
            <Highlight text={session.label} words={words} />
          </span>
        )}
        <span
          className={cn(
            "truncate",
            session ? "text-xs text-muted-foreground" : "text-sm",
            sandbox.label === sandbox.id && "font-mono"
          )}
        >
          <Highlight text={sandbox.label} words={words} />
        </span>
      </span>
      <span className="text-xs whitespace-nowrap text-muted-foreground">
        {session?.alert ? (
          <span className="font-medium text-foreground">{ALERT_LABEL[session.alert.kind]}</span>
        ) : session ? (
          STATUS_LABEL[session.status]
        ) : (
          (status ?? "sem sessão")
        )}
      </span>
      {reason && (
        <span className="col-start-2 col-end-4 min-w-0">
          <ReasonText reason={reason} words={words} lead={32} />
        </span>
      )}
    </div>
  )
}
