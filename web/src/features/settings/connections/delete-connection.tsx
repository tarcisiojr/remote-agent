import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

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
import { Skeleton } from "@/components/ui/skeleton"
import { api, type Connection } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { LoadError } from "../load-error"
import { UsageDetails, type UsageLinks } from "./usage-details"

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
    mutationFn: () => api.deleteConnection(c.id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.connections }),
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
            O token sai do cofre. Ele continua válido no servidor até você revogá-lo lá.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <ConnectionUsage
          id={c.id}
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

function ConnectionUsage({ id, onShowSandbox, onOpenAutomation }: { id: string } & UsageLinks) {
  const usage = useQuery({
    queryKey: queryKeys.connectionUsage(id),
    queryFn: () => api.getConnectionUsage(id),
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
      title="Param de falar com o repositório até você escolher outra conta em cada um:"
      empty="Nenhuma sandbox ou gatilho usa esta conta."
      onShowSandbox={onShowSandbox}
      onOpenAutomation={onOpenAutomation}
    />
  )
}
