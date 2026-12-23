import { useEffect, useRef, useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { PauseIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Spinner } from "@/components/ui/spinner"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import type { RunningLimit } from "@/lib/running-limit"
import { toastError } from "@/lib/toast-error"

/** O que fazer para abrir a vaga; `goal` é "criar esta" ou "retomar Tal". */
function advice({ team, sandboxes }: RunningLimit, goal: string) {
  if (sandboxes.length === 0) {
    return "Nenhuma das ligadas é sua para suspender. Espere alguém liberar uma vaga ou peça à administração para aumentar o limite."
  }
  return `Suspenda uma${team ? " das que ocupam vagas nele" : ""} para ${goal}. Suspender guarda os arquivos e a conversa, e dá para retomar depois.`
}

/** As ligadas que ocupam as vagas; suspender uma libera a vaga e segue com o pedido. A de outra pessoa pede confirmação. */
function RunningList({
  sandboxes,
  pending,
  onFreed,
}: {
  sandboxes: RunningLimit["sandboxes"]
  /** O pedido que esperava a vaga está sendo refeito. */
  pending: boolean
  onFreed: () => void
}) {
  const queryClient = useQueryClient()
  const suspend = useMutation({
    mutationFn: (id: string) => api.suspendSandbox(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })
      onFreed()
    },
    onError: toastError("Não foi possível suspender"),
  })
  const [asking, setAsking] = useState("")
  const busy = suspend.isPending || pending
  return (
    <ul className="flex flex-col divide-y divide-border border-y border-border">
      {sandboxes.map(({ id, title, ownerName }) => (
        <li key={id} className="flex min-h-10 flex-wrap items-center gap-x-2 gap-y-1 py-1">
          <span className="flex min-w-0 flex-1 flex-col text-sm">
            <span className="truncate" title={title ? `${title} (${id})` : id}>
              {title || <span className="font-mono">{id}</span>}
            </span>
            {ownerName && <span className="truncate text-xs text-muted-foreground">De {ownerName}</span>}
          </span>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={`Suspender ${title || id}${ownerName ? `, de ${ownerName},` : ""} e continuar`}
            aria-expanded={ownerName ? asking === id : undefined}
            disabled={busy}
            onClick={() => (ownerName ? setAsking(asking === id ? "" : id) : suspend.mutate(id))}
          >
            {busy && suspend.variables === id ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <PauseIcon data-icon="inline-start" />
            )}
            Suspender
          </Button>
          {ownerName && asking === id && (
            <div
              role="group"
              aria-label={`Suspender a sandbox de ${ownerName}?`}
              className="flex w-full flex-col gap-2 pb-2"
            >
              <p className="text-sm text-pretty">
                Esta sandbox é de {ownerName}. Suspender interrompe o que estiver rodando nela.
              </p>
              <div className="flex flex-wrap gap-2">
                <Button
                  type="button"
                  size="sm"
                  className="pointer-coarse:h-11"
                  disabled={busy}
                  onClick={() => suspend.mutate(id)}
                >
                  Suspender mesmo assim
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="pointer-coarse:h-11"
                  autoFocus // um segundo Enter não suspende
                  disabled={busy}
                  onClick={(e) => {
                    e.currentTarget.closest("li")?.querySelector("button")?.focus()
                    setAsking("")
                  }}
                >
                  Manter ligada
                </Button>
              </div>
            </div>
          )}
        </li>
      ))}
    </ul>
  )
}

type LimitProps = Omit<Parameters<typeof RunningList>[0], "sandboxes">

/** A recusa dentro do formulário de criação. */
export function RunningLimitNote({ limit, ...props }: LimitProps & { limit: RunningLimit }) {
  // Num formulário alto, a recusa nasce abaixo da dobra.
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    ref.current?.scrollIntoView?.({ block: "nearest" })
  }, [])
  return (
    <div ref={ref} role="alert" className="flex flex-col gap-2">
      <p className="text-sm font-medium">
        {limit.team ? "O time está no limite de sandboxes ligadas" : "Você está no limite de sandboxes ligadas"}
      </p>
      <p className="text-sm text-pretty text-muted-foreground">{advice(limit, "criar esta")}</p>
      {limit.sandboxes.length > 0 && <RunningList sandboxes={limit.sandboxes} {...props} />}
    </div>
  )
}

/** A recusa ao retomar `label`, que não tem um formulário onde aparecer. */
export function RunningLimitDialog({
  label,
  limit,
  onClose,
  ...props
}: LimitProps & {
  label: string
  /** Nulo, fechado. */
  limit: RunningLimit | null
  onClose: () => void
}) {
  return (
    <Dialog open={limit !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {limit?.team ? "Limite de sandboxes ligadas do time" : "Limite de sandboxes ligadas"}
          </DialogTitle>
          <DialogDescription>{limit && advice(limit, `retomar ${label}`)}</DialogDescription>
        </DialogHeader>
        {limit && limit.sandboxes.length > 0 && <RunningList sandboxes={limit.sandboxes} {...props} />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />}>
            {limit?.sandboxes.length ? "Cancelar" : "Fechar"}
          </DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
