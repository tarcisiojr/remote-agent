import { useId, useState, type KeyboardEvent } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api, type Suggestion } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { answerText } from "@/lib/sharing"
import { toastError } from "@/lib/toast-error"
import { cn } from "@/lib/utils"
import { useSuggestions } from "./use-sharing"

/** O maior texto que a API aceita, em caracteres. */
const MAX_LENGTH = 2000
const count = new Intl.NumberFormat("pt-BR")

/** Onde quem acompanha escreve ao dono da sessão, e o que ele respondeu. */
export function SuggestField({ shareId, owner, now }: { shareId: string; owner: string; now: Date }) {
  const id = useId()
  const queryClient = useQueryClient()
  const { data: mine = [] } = useSuggestions(shareId)
  const [text, setText] = useState("")
  const send = useMutation({
    mutationFn: () => api.suggest(shareId, text),
    onSuccess: () => setText(""),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.suggestions(shareId) }),
  })
  const length = [...text].length
  const tooLong = length > MAX_LENGTH
  const ready = text.trim() !== "" && !tooLong && !send.isPending
  const submit = () => ready && send.mutate()
  const onKeyDown = (e: KeyboardEvent) => {
    // Enter sozinho quebra a linha: enviar sem querer mostraria um texto pela metade.
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
      e.preventDefault()
      submit()
    }
  }
  return (
    <section
      aria-label={`Sugestões para ${owner}`}
      className="group/suggest shrink-0 border-t border-border bg-background"
    >
      <form
        className="px-4 py-2.5"
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        <Field className="gap-1.5" data-invalid={send.isError || tooLong}>
          <div className="flex items-baseline justify-between gap-3">
            <FieldLabel htmlFor={id}>Sugerir um texto para o agente</FieldLabel>
            <span
              id={`${id}-count`}
              className={cn("text-xs text-muted-foreground tabular-nums", tooLong && "font-medium text-destructive")}
            >
              {count.format(length)} de {count.format(MAX_LENGTH)}
            </span>
          </div>
          <div className="flex items-end gap-2">
            <Textarea
              id={id}
              rows={1}
              value={text}
              aria-describedby={`${id}-help ${id}-count`}
              aria-invalid={send.isError || tooLong}
              readOnly={send.isPending}
              className="max-h-32 min-h-8 flex-1 resize-none py-1.5 pointer-coarse:min-h-11 pointer-coarse:py-2.5"
              onChange={(e) => {
                setText(e.target.value)
                send.reset()
              }}
              onKeyDown={onKeyDown}
            />
            <Button type="submit" aria-disabled={!ready} className="aria-disabled:opacity-50 pointer-coarse:h-11">
              {send.isPending && <Spinner data-icon="inline-start" />}
              Sugerir
            </Button>
          </div>
          {send.isError && <FieldError>{send.error.message}</FieldError>}
          <FieldDescription id={`${id}-help`} className="text-xs">
            {owner} lê antes. O agente só recebe o texto se {owner} aceitar.
            <span className="pointer-coarse:hidden"> Ctrl ou ⌘ + Enter também envia.</span>
          </FieldDescription>
        </Field>
      </form>
      <Answered suggestions={mine} owner={owner} />
      {mine.length > 0 && <Mine shareId={shareId} suggestions={mine} owner={owner} now={now} />}
    </section>
  )
}

/** Diz a resposta mais recente a quem usa leitor de tela, sem repetir o texto. */
function Answered({ suggestions, owner }: { suggestions: Suggestion[]; owner: string }) {
  const last = suggestions
    .filter((s) => s.answeredAt && s.state !== "withdrawn")
    .sort((a, b) => Date.parse(b.answeredAt ?? "") - Date.parse(a.answeredAt ?? ""))[0]
  return (
    <p role="status" className="sr-only">
      {last && <span key={`${last.id}${last.delivery}`}>{answerText(last, owner)}</span>}
    </p>
  )
}

function Mine({
  shareId,
  suggestions,
  owner,
  now,
}: {
  shareId: string
  suggestions: Suggestion[]
  owner: string
  now: Date
}) {
  const queryClient = useQueryClient()
  const withdraw = useMutation({
    mutationFn: (id: string) => api.withdrawSuggestion(shareId, id),
    onError: toastError("Não foi possível retirar a sugestão"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.suggestions(shareId) }),
  })
  const newest = [...suggestions].sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt))
  return (
    // Com o teclado do celular aberto, a altura que resta é da tela da sessão.
    <ul
      aria-label="Suas sugestões"
      tabIndex={0}
      className="max-h-32 divide-y divide-border overflow-y-auto overscroll-contain border-t border-border outline-hidden focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset pointer-coarse:group-has-[textarea:focus]/suggest:hidden"
    >
      {newest.map((s) => (
        <li key={s.id} className="flex items-center gap-3 px-4 py-1.5">
          <div className="min-w-0 flex-1">
            <p className="line-clamp-2 text-sm wrap-anywhere" title={s.text}>
              {s.text}
            </p>
            <p className="text-xs text-muted-foreground">
              {answerText(s, owner)} · {formatRelative(new Date(s.answeredAt ?? s.createdAt), now)}
            </p>
          </div>
          {s.state === "pending" && (
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={withdraw.isPending}
              onClick={() => withdraw.mutate(s.id)}
            >
              Retirar
            </Button>
          )}
        </li>
      ))}
    </ul>
  )
}
