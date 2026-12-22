import { useMutation, useQueryClient } from "@tanstack/react-query"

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
import { AccountField, RepoBlocked } from "@/features/connections/account-field"
import { useAccountChoice } from "@/features/connections/use-connections"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import type { SandboxView } from "../sessions/model"

interface AccountDialogProps {
  sandbox: Pick<SandboxView, "id" | "repoUrl" | "connectionId" | "teamId">
  open: boolean
  onOpenChange: (open: boolean) => void
}

/** Troca a conta de código com que a sandbox fala com o repositório. */
export function AccountDialog({ sandbox, open, onOpenChange }: AccountDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        {/* Montado a cada abertura: começa sempre com a conta atual. */}
        <AccountForm sandbox={sandbox} onDone={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  )
}

function AccountForm({ sandbox, onDone }: { sandbox: AccountDialogProps["sandbox"]; onDone: () => void }) {
  const queryClient = useQueryClient()
  const choice = useAccountChoice(sandbox.repoUrl ?? "", sandbox.connectionId, sandbox.teamId)
  const save = useMutation({
    mutationFn: (connectionId: string) => api.setSandboxConnection(sandbox.id, connectionId),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })
      onDone()
    },
    onError: toastError("Não foi possível trocar a conta"),
  })
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (choice.picked && !save.isPending) save.mutate(choice.picked)
      }}
    >
      <DialogHeader>
        <DialogTitle>Trocar a conta de código</DialogTitle>
        <DialogDescription>
          Vale a partir do próximo clone, push ou MR desta sandbox. O que já foi enviado continua com a conta anterior.
        </DialogDescription>
      </DialogHeader>
      <AccountField id="sandbox-account" choice={choice} />
      <RepoBlocked reason={choice.blocked} />
      {choice.missing && (
        <p className="text-sm text-muted-foreground">
          A conta desta sandbox não está mais disponível, e nenhuma outra é deste servidor. Conecte uma em
          Configurações, Contas de código.
        </p>
      )}
      <DialogFooter>
        <DialogClose render={<Button type="button" variant="outline" />}>Cancelar</DialogClose>
        <Button type="submit" disabled={!choice.picked || choice.blocked !== "" || save.isPending}>
          {save.isPending && <Spinner data-icon="inline-start" />}
          Salvar
        </Button>
      </DialogFooter>
    </form>
  )
}
