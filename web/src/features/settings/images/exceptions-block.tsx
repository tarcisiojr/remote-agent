import { useRef, useState } from "react"
import { flushSync } from "react-dom"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe } from "@/features/auth/auth-gate"
import { api, type ImageException } from "@/lib/api"
import { day } from "@/lib/image-check"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"
import { ExceptionForm } from "./exception-form"

/** As falhas aceitas, por quem, por quê e até quando. */
export function ExceptionsBlock() {
  const queryClient = useQueryClient()
  const manages = allows(useMe(), "images:exceptions")
  const list = useQuery({ queryKey: queryKeys.imageExceptions, queryFn: () => api.listImageExceptions() })
  const blueprints = useQuery({ queryKey: queryKeys.blueprints, queryFn: () => api.listBlueprints() })
  const agents = useQuery({ queryKey: queryKeys.agents, queryFn: () => api.listAgents() })
  // Só um agente com instalação própria tem uma imagem que as regras impedem.
  const installed = agents.data?.filter((a) => a.custom && a.install) ?? []
  const [adding, setAdding] = useState(false)
  const addButton = useRef<HTMLButtonElement>(null)
  const revoke = useMutation({
    mutationFn: (id: string) => api.revokeImageException(id),
    onSuccess: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.images }),
        queryClient.invalidateQueries({ queryKey: queryKeys.blueprints }),
      ]),
    onError: toastError("Não foi possível encerrar a exceção"),
  })
  const where = (e: ImageException) => {
    if (e.scope === "organization") return "Em todas as imagens"
    if (e.scope === "agent") return `No agente ${agents.data?.find((a) => a.id === e.targetId)?.name ?? e.targetId}`
    return `No blueprint ${blueprints.data?.find((b) => b.id === e.targetId)?.name ?? e.targetId}`
  }
  const now = new Date().toISOString()
  const active = list.data?.filter((e) => !e.revokedAt && e.expiresAt > now) ?? []
  const past = (list.data?.length ?? 0) - active.length
  return (
    <SettingsGroupBlock title="Exceções das imagens">
      {list.isPending && <Skeleton className="h-16 w-full" />}
      {list.isError && <LoadError what="as exceções" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isSuccess && active.length === 0 && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Nenhuma em vigor.{" "}
          {manages && "Para aceitar uma falha por um prazo, abra o blueprint, veja as falhas da versão e use Aceitar."}
        </p>
      )}
      {active.length > 0 && (
        <ul className="flex flex-col divide-y divide-border border-y border-border">
          {active.map((e) => {
            const what = e.kind === "unverified" ? "Imagem não verificada" : `${e.vulnId} em ${e.package}`
            return (
              <li key={e.id} className="flex items-start gap-3 py-2.5">
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className={`text-sm break-words ${e.kind === "unverified" ? "" : "font-mono"}`}>{what}</span>
                  <span className="max-w-[65ch] text-sm break-words text-muted-foreground">{e.reason}</span>
                  <span className="text-xs text-muted-foreground">
                    {where(e)}. Aceita por {e.author}, vence em {day(e.expiresAt)}.
                  </span>
                </div>
                {manages && (
                  <ConfirmDeleteButton
                    label={`Encerrar a exceção: ${what}`}
                    title="Encerrar a exceção agora?"
                    description="A imagem volta a seguir a regra. Se ela impedir, não abre sandboxes novas; as abertas continuam."
                    confirmLabel="Encerrar"
                    disabled={revoke.isPending}
                    onConfirm={() => revoke.mutate(e.id)}
                  />
                )}
              </li>
            )
          })}
        </ul>
      )}
      {past > 0 && (
        <p className="text-xs text-muted-foreground">
          {past === 1 ? "1 já venceu ou foi encerrada" : `${past} já venceram ou foram encerradas`}. O histórico está na
          auditoria.
        </p>
      )}
      {manages && installed.length > 0 && !adding && (
        <Button
          ref={addButton}
          variant="outline"
          size="sm"
          className="self-start pointer-coarse:h-11"
          onClick={() => setAdding(true)}
        >
          Aceitar para um agente
        </Button>
      )}
      {adding && (
        <ExceptionForm
          agents={installed.map((a) => ({ value: a.id, label: a.name }))}
          onClose={() => {
            flushSync(() => setAdding(false)) // o botão volta já, para receber o foco
            addButton.current?.focus()
          }}
        />
      )}
    </SettingsGroupBlock>
  )
}
