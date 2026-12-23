import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Trash2Icon } from "lucide-react"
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
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type Connection } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { hostOf, SCM } from "@/lib/scm"
import { toastError } from "@/lib/toast-error"
import { LoadError } from "../load-error"
import { UsageDetails, type UsageLinks } from "./usage-details"

/** Apagar, na linha que não tem outras ações para juntar num menu. */
export function DeleteConnectionButton({ connection: c, links }: { connection: Connection; links: UsageLinks }) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button
        variant="ghost"
        size="icon-sm"
        className="pointer-coarse:size-11"
        aria-label={`Apagar ${c.name}`}
        title="Apagar"
        onClick={() => setOpen(true)}
      >
        <Trash2Icon />
      </Button>
      <DeleteConnectionDialog connection={c} links={links} open={open} onOpenChange={setOpen} />
    </>
  )
}

/** Apaga a conta depois de mostrar o que deixa de funcionar com ela. */
export function DeleteConnectionDialog({
  connection: c,
  links,
  open,
  onOpenChange: setOpen,
}: {
  connection: Connection
  links: UsageLinks
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const queryClient = useQueryClient()
  const remove = useMutation({
    mutationFn: () => api.deleteConnection(c.id, c.teamId),
    onSuccess: (done) => {
      if (done?.revocation === "revoked")
        toast.success(`Conta apagada, e o acesso no ${SCM[c.provider].name}, revogado`)
      if (done?.revocation === "failed") {
        toast.warning(`Conta apagada, mas o ${SCM[c.provider].name} não confirmou a revogação`, {
          description: `Revogue o acesso da aplicação nas configurações da sua conta em ${hostOf(c.baseUrl)}.`,
        })
      }
      return queryClient.invalidateQueries({ queryKey: queryKeys.connections })
    },
    onError: toastError("Não foi possível apagar a conta"),
  })
  const follow = (go: () => void) => () => {
    setOpen(false)
    go()
  }
  return (
    <AlertDialog open={open} onOpenChange={setOpen}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Apagar {c.name}?</AlertDialogTitle>
          <AlertDialogDescription>
            {c.auth === "installation"
              ? "Os acessos em uso são encerrados. O App continua instalado no servidor: para tirá-lo, desinstale-o lá."
              : c.reconnect
                ? "O acesso sai do cofre. A conta está parada: confira no servidor se a autorização acabou, e revogue-a lá se não."
                : c.auth === "oauth"
                  ? "O acesso sai do cofre e é revogado no servidor, se ele responder."
                  : "O token sai do cofre. Ele continua válido no servidor até você revogá-lo lá."}
            {c.teamId && " O que o time já publicou com ela continua no servidor, em nome dela."}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <ConnectionUsage
          id={c.id}
          teamId={c.teamId}
          onShowSandbox={(id) => follow(() => links.onShowSandbox(id))()}
          onOpenAutomation={follow(links.onOpenAutomation)}
        />
        <AlertDialogFooter>
          <AlertDialogCancel>Cancelar</AlertDialogCancel>
          <AlertDialogAction variant="destructive" disabled={remove.isPending} onClick={() => remove.mutate()}>
            Apagar conta
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

function ConnectionUsage({
  id,
  teamId,
  onShowSandbox,
  onOpenAutomation,
}: { id: string; teamId?: string } & UsageLinks) {
  const usage = useQuery({
    queryKey: queryKeys.connectionUsage(id),
    queryFn: () => api.getConnectionUsage(id, teamId),
    // O uso muda sem passar por aqui: cada abertura confere de novo.
    staleTime: 0,
  })
  if (usage.isPending) {
    return <Skeleton className="h-16 w-full" />
  }
  if (usage.isError) {
    return <LoadError what="o que usa a conta" error={usage.error} onRetry={() => void usage.refetch()} />
  }
  return (
    <UsageDetails
      usage={usage.data}
      title={
        teamId
          ? "Param de falar com o repositório até o dono escolher outra conta em cada um:"
          : "Param de falar com o repositório até você escolher outra conta em cada um:"
      }
      empty={
        teamId ? "Nenhuma sandbox ou gatilho do time usa esta conta." : "Nenhuma sandbox ou gatilho usa esta conta."
      }
      onShowSandbox={onShowSandbox}
      onOpenAutomation={onOpenAutomation}
    />
  )
}
