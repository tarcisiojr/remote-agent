import { useRef, useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { api, type SandboxInfo } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { END_SESSION, leaveSession } from "./ending"
import type { SessionView } from "./model"

/** Confirma e encerra a sessão pedida. Pede confirmação sempre: não tem volta. */
export function EndSessionDialog({
  session,
  onClose,
  onEnded,
}: {
  /** Sessão a encerrar, como estava quando a pessoa pediu; null deixa o diálogo fechado. */
  session: SessionView | null
  onClose: () => void
  onEnded: (session: SessionView) => void
}) {
  // O texto continua na tela enquanto o diálogo some.
  const [shown, setShown] = useState(session)
  if (session && session !== shown) {
    setShown(session)
  }
  const nextFocus = useRef<HTMLElement | null>(null)
  const queryClient = useQueryClient()
  const end = useMutation({
    mutationKey: END_SESSION,
    mutationFn: (s: SessionView) => api.killSession(s.sandboxId, s.name),
    onSuccess: async (_, s) => {
      // Uma lista pedida antes de encerrar traria a sessão de volta.
      await queryClient.cancelQueries({ queryKey: queryKeys.sandboxes })
      nextFocus.current = leaveSession(s.key)
      queryClient.setQueryData<SandboxInfo[]>(queryKeys.sandboxes, (list) => list && withoutSession(list, s))
      toast.success(`Sessão ${s.label} encerrada`)
      onEnded(s)
    },
    onError: (err, s) => toastError(`Não foi possível encerrar ${s.label}`)(err),
  })
  const confirm = (s: SessionView) => {
    const ending = queryClient.isMutating({
      mutationKey: END_SESSION,
      predicate: (m) => (m.state.variables as SessionView).key === s.key,
    })
    if (ending === 0) {
      nextFocus.current = null
      end.mutate(s)
    }
  }

  return (
    <AlertDialog open={session !== null} onOpenChange={(open) => !open && onClose()}>
      {shown && (
        // Se a sessão acabar antes de o diálogo sumir, o botão que o abriu já não existe.
        <AlertDialogContent finalFocus={() => !movedOn() && (nextFocus.current ?? true)}>
          <AlertDialogHeader>
            <AlertDialogTitle className="max-w-full break-words">Encerrar {shown.label}?</AlertDialogTitle>
            <AlertDialogDescription className="max-w-full break-words">
              {shown.status === "active" && (
                <strong className="font-medium text-foreground">
                  O agente parece estar trabalhando agora e vai parar no meio.{" "}
                </strong>
              )}
              Os processos desta sessão em {shown.sandboxLabel}, inclusive o agente, serão finalizados. Os arquivos do
              workspace continuam na sandbox.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel className="pointer-coarse:h-11">Cancelar</AlertDialogCancel>
            <AlertDialogAction variant="destructive" className="pointer-coarse:h-11" onClick={() => confirm(shown)}>
              Encerrar sessão
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      )}
    </AlertDialog>
  )
}

/** Diz se a pessoa já levou o foco para fora do diálogo, que ainda está sumindo. */
function movedOn(): boolean {
  const active = document.activeElement
  return active !== null && active !== document.body && !active.closest("[role=alertdialog]")
}

function withoutSession(sandboxes: SandboxInfo[], { sandboxId, name }: SessionView): SandboxInfo[] {
  return sandboxes.map((s) =>
    s.id === sandboxId ? { ...s, sessions: (s.sessions ?? []).filter((other) => other.name !== name) } : s
  )
}
