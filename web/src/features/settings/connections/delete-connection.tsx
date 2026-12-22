import { useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Trash2Icon } from "lucide-react"

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { sandboxLabel } from "@/features/sessions/model"
import { api, type Connection } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { LoadError } from "../load-error"

/** Aonde levam os nomes do que usa uma conta. */
export interface UsageLinks {
  onShowSandbox: (sandboxId: string) => void
  onOpenAutomation: () => void
}

/** Apaga a conta depois de mostrar o que deixa de funcionar com ela. */
export function DeleteConnectionButton({ connection: c, links }: { connection: Connection; links: UsageLinks }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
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
      <AlertDialogTrigger
        render={
          <Button
            variant="ghost"
            size="icon-sm"
            className="pointer-coarse:size-11"
            aria-label={`Apagar ${c.name}`}
            title="Apagar"
            disabled={remove.isPending}
          />
        }
      >
        <Trash2Icon />
      </AlertDialogTrigger>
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
          <AlertDialogAction variant="destructive" onClick={() => remove.mutate()}>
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
  const { sandboxes, triggers } = usage.data
  if (sandboxes.length + triggers.length === 0) {
    return <p className="text-sm text-muted-foreground">Nenhuma sandbox ou gatilho usa esta conta.</p>
  }
  return (
    <div className="flex min-w-0 flex-col gap-3 text-sm">
      <p>Param de falar com o repositório até você escolher outra conta em cada um:</p>
      <div className="flex max-h-56 flex-col gap-3 overflow-y-auto">
        {sandboxes.length > 0 && (
          <UsageList title="Sandboxes">
            {sandboxes.map((s) => (
              <UsageItem key={s.id} repoUrl={s.repoUrl} onClick={() => onShowSandbox(s.id)}>
                {sandboxLabel(s)}
              </UsageItem>
            ))}
          </UsageList>
        )}
        {triggers.length > 0 && (
          <UsageList title="Gatilhos e tarefas agendadas">
            {triggers.map((t) => (
              <UsageItem key={t.id} repoUrl={t.repoUrl} onClick={onOpenAutomation}>
                {t.name || "Gatilho do repositório"}
              </UsageItem>
            ))}
          </UsageList>
        )}
      </div>
    </div>
  )
}

function UsageList({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-1">
      <h3 className="text-xs font-medium text-muted-foreground">{title}</h3>
      <ul className="flex flex-col">{children}</ul>
    </section>
  )
}

function UsageItem({ repoUrl, onClick, children }: { repoUrl: string; onClick: () => void; children: ReactNode }) {
  return (
    <li className="flex min-w-0 flex-wrap items-baseline gap-x-2">
      <Button variant="link" size="sm" className="h-7 max-w-full px-0 pointer-coarse:h-11" onClick={onClick}>
        <span className="truncate">{children}</span>
      </Button>
      <span className="min-w-0 truncate font-mono text-xs text-muted-foreground">
        {repoUrl.replace(/^https:\/\//, "")}
      </span>
    </li>
  )
}
