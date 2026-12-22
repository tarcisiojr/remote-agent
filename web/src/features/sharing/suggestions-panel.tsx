import { useId, useRef, useState, type RefObject } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { MessageSquarePlusIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@/components/ui/popover"
import { Sheet, SheetContent, SheetTitle, SheetTrigger } from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import type { SessionView } from "@/features/sessions/model"
import { useIsMobile } from "@/hooks/use-mobile"
import { api, ApiError, type Suggestion, type SuggestionAcceptance } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"
import { useSuggestionNotice } from "./use-sharing"

interface SuggestionsProps {
  session: SessionView
  suggestions: Suggestion[]
  now: Date
  /** Devolve o foco ao terminal. */
  onTerminal: () => void
}

/**
 * O que quem acompanha sugeriu ao agente. O painel nunca abre sozinho nem tem atalho:
 * quem digita no terminal poderia aceitar sem querer.
 */
export function SuggestionsPanel({ session, suggestions, now, onTerminal }: SuggestionsProps) {
  const [open, setOpen] = useState(false)
  const mobile = useIsMobile()
  const title = useRef<HTMLHeadingElement>(null)
  // Depois de responder à última, ou de mandar uma ao agente, o assunto é o terminal.
  const toTerminal = useRef(false)
  useSuggestionNotice(suggestions, open, () => setOpen(true))
  if (suggestions.length === 0 && !open) {
    return null
  }
  const change = (next: boolean) => {
    toTerminal.current = false
    setOpen(next)
  }
  const trigger = (
    <Button
      variant="ghost"
      size="sm"
      title="Sugestões"
      aria-label={`Sugestões (${suggestions.length})`}
      className="relative pointer-coarse:h-11 pointer-coarse:min-w-11"
    >
      <MessageSquarePlusIcon data-icon="inline-start" />
      <Badge
        aria-hidden
        className="absolute bottom-1/2 left-1/2 mb-0.5 ml-0.5 h-4 min-w-4 px-1 text-[0.6875rem] tabular-nums @min-[72rem]/header:static @min-[72rem]/header:order-last @min-[72rem]/header:m-0"
      >
        {suggestions.length}
      </Badge>
      <span aria-hidden className="hidden @min-[72rem]/header:inline">
        Sugestões
      </span>
    </Button>
  )
  const finalFocus = () => {
    if (!toTerminal.current && suggestions.length > 0) {
      return true
    }
    onTerminal()
    return false
  }
  const body = (
    <SuggestionList
      session={session}
      suggestions={suggestions}
      now={now}
      title={title}
      onDone={() => {
        toTerminal.current = true
        setOpen(false)
      }}
    />
  )
  const heading = "Sugestões para o agente"
  if (mobile) {
    return (
      <Sheet open={open} onOpenChange={change}>
        <SheetTrigger render={trigger} />
        <SheetContent
          side="bottom"
          initialFocus={title}
          finalFocus={finalFocus}
          className="max-h-[85dvh] gap-3 overflow-y-auto rounded-t-lg p-4"
        >
          <SheetTitle ref={title} tabIndex={-1} className="pr-10 outline-hidden">
            {heading}
          </SheetTitle>
          {body}
        </SheetContent>
      </Sheet>
    )
  }
  return (
    <Popover open={open} onOpenChange={change}>
      <PopoverTrigger render={trigger} />
      <PopoverContent
        align="end"
        initialFocus={title}
        finalFocus={finalFocus}
        className="w-104 max-w-[calc(100vw-1rem)] gap-3 p-3"
      >
        <PopoverTitle ref={title} tabIndex={-1} className="outline-hidden">
          {heading}
        </PopoverTitle>
        {body}
      </PopoverContent>
    </Popover>
  )
}

const DRAFT = "draft"
/** Por que não dá para aceitar agora, pelo código da recusa. */
const WHY: Record<string, string> = {
  agent_busy: "O agente está trabalhando. Você pode aceitar quando ele parar.",
  agent_waiting:
    "O agente espera uma resposta sua. Responda no terminal antes: o Enter da sugestão responderia por você.",
  agent_unknown: "Não dá para saber se este agente está pronto para receber texto. Copie e cole no terminal.",
  [DRAFT]: "Você digitou algo no terminal. Apague ou envie antes. Se a linha já está vazia, confirme.",
}

/** O que a lista de sessões já conta sobre o agente. */
function blockedBy({ input }: SessionView): string | null {
  if (input === "ready") return null
  return input ? `agent_${input}` : "agent_unknown"
}

function SuggestionList({
  session,
  suggestions,
  now,
  title,
  onDone,
}: Omit<SuggestionsProps, "onTerminal"> & { title: RefObject<HTMLHeadingElement | null>; onDone: () => void }) {
  const id = useId()
  const queryClient = useQueryClient()
  // A lista de sessões atrasa uns segundos: quem decide é a sandbox, ao aceitar.
  const [refused, setRefused] = useState<{ code: string; input: SessionView["input"] } | null>(null)
  const last = refused?.input === session.input ? refused?.code : undefined
  const blocked = blockedBy(session)
  const why = blocked ?? last
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.sessionShares(session.sandboxId, session.name) })
    void queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })
  }

  const accept = useMutation({
    mutationFn: ({ s, ...how }: { s: Suggestion } & Omit<SuggestionAcceptance, "digest">) =>
      api.acceptSuggestion(session.sandboxId, s.id, { digest: s.digest, ...how }),
    onMutate: () => setRefused(null),
    onSuccess: ({ delivery, name }) => {
      announce(delivery, name)
      onDone()
    },
    onError: (err) => {
      if (err instanceof ApiError && err.code in WHY) {
        setRefused({ code: err.code, input: session.input })
      } else {
        toastError("Não foi possível aceitar a sugestão")(err)
      }
    },
    onSettled: refresh,
  })
  const refuse = useMutation({
    mutationFn: (s: Suggestion) => api.refuseSuggestion(session.sandboxId, s.id),
    onSuccess: () => {
      if (suggestions.length === 1) {
        onDone()
      } else {
        title.current?.focus() // o botão usado some com o item
      }
    },
    onError: toastError("Não foi possível recusar a sugestão"),
    onSettled: refresh,
  })
  const copy = async (s: Suggestion) => {
    try {
      await navigator.clipboard.writeText(s.text)
    } catch {
      toast.error("O navegador não deixou copiar", { description: "Selecione o texto da sugestão e copie." })
      return
    }
    accept.mutate({ s, copied: true })
  }
  const pending = accept.isPending || refuse.isPending

  if (suggestions.length === 0) {
    return <p className="text-muted-foreground">Nenhuma sugestão espera resposta.</p>
  }
  return (
    <>
      <p id={`${id}-means`} className="text-pretty text-muted-foreground">
        O agente vai tratar isto como um pedido seu, com as suas contas e permissões.
      </p>
      <p id={`${id}-why`} role="status" className="font-medium text-pretty empty:hidden">
        {why && WHY[why]}
      </p>
      <ul className="flex flex-col divide-y divide-border border-t border-border">
        {suggestions.map((s) => (
          <li key={s.id} className="flex flex-col gap-2 py-3 last:pb-0">
            <p className="flex items-baseline justify-between gap-3">
              <span className="min-w-0 truncate font-medium">{s.name}</span>
              <span className="shrink-0 text-xs text-muted-foreground">
                {formatRelative(new Date(s.createdAt), now)}
              </span>
            </p>
            <p
              role="group"
              aria-label={`O que o agente recebe, de ${s.name}`}
              tabIndex={0}
              className="max-h-40 overflow-y-auto overscroll-contain rounded-md bg-muted px-2.5 py-2 wrap-anywhere outline-hidden focus-visible:ring-2 focus-visible:ring-ring"
            >
              {s.text}
            </p>
            <div className="flex flex-wrap justify-end gap-2">
              <Button
                variant="outline"
                size="sm"
                className="pointer-coarse:h-11"
                aria-label={`Recusar a sugestão de ${s.name}`}
                disabled={pending}
                onClick={() => refuse.mutate(s)}
              >
                Recusar
              </Button>
              {why === "agent_unknown" ? (
                <Button
                  size="sm"
                  className="pointer-coarse:h-11"
                  aria-label={`Copiar a sugestão de ${s.name}`}
                  aria-describedby={`${id}-why ${id}-means`}
                  disabled={pending}
                  onClick={() => void copy(s)}
                >
                  Copiar
                </Button>
              ) : (
                <Button
                  size="sm"
                  className="aria-disabled:opacity-50 pointer-coarse:h-11"
                  aria-label={
                    why === DRAFT
                      ? `A linha está vazia, enviar a sugestão de ${s.name}`
                      : `Aceitar a sugestão de ${s.name}`
                  }
                  aria-describedby={`${id}-why ${id}-means`}
                  // Continua focável, para o motivo ser lido.
                  aria-disabled={blocked !== null || pending}
                  onClick={() => blocked === null && !pending && accept.mutate({ s, lineEmpty: why === DRAFT })}
                >
                  {accept.isPending && accept.variables.s.id === s.id && <Spinner data-icon="inline-start" />}
                  {why === DRAFT ? "A linha está vazia, enviar" : "Aceitar"}
                </Button>
              )}
            </div>
          </li>
        ))}
      </ul>
    </>
  )
}

/** Diz o que houve no terminal com a sugestão aceita. */
function announce(delivery: Suggestion["delivery"], name: string) {
  switch (delivery) {
    case "sent":
      return toast.success(`O agente recebeu a sugestão de ${name}`)
    case "copied":
      return toast.success("Texto copiado", { description: "Cole no terminal." })
    case "unsent":
      return toast.warning("A sugestão não foi enviada", {
        description: "O texto está na linha do terminal, sem enviar. Confira e tecle Enter, ou apague.",
        duration: 15_000,
      })
    default:
      return toast.warning("Não foi possível confirmar se chegou", {
        description: "Olhe o terminal antes de repetir.",
        duration: 15_000,
      })
  }
}
