import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { CircleAlertIcon, FolderGit2Icon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { AccountField, RepoBlocked } from "@/features/connections/account-field"
import { canChooseAccount, useAccountChoice, useConnections } from "@/features/connections/use-connections"
import { api, type Trigger } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { triggerTitle } from "./trigger-title"

/**
 * Conta de código com que o gatilho age. Só o dono a vê, e só quando há outra
 * a escolher ou quando a dele foi apagada.
 */
export function TriggerAccountEditor({ trigger }: { trigger: Trigger }) {
  const connections = useConnections()
  const [open, setOpen] = useState(false)
  if (
    !allows(trigger, "trigger:account") ||
    !canChooseAccount(connections.data, trigger.repoUrl, trigger.connectionId)
  ) {
    return null
  }
  const current = connections.data?.find((c) => c.id === trigger.connectionId)
  const gone = !current && !!trigger.connectionId
  const summary = current?.name ?? (gone ? "Conta de código apagada: escolha outra" : "Escolher a conta de código")
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="-ml-2 max-w-full justify-start px-2 font-normal text-muted-foreground pointer-coarse:h-11"
            aria-label={`${summary}: trocar a conta de código do gatilho de ${triggerTitle(trigger)}`}
          >
            {gone ? (
              <CircleAlertIcon data-icon="inline-start" className="text-warning" />
            ) : (
              <FolderGit2Icon data-icon="inline-start" />
            )}
            <span className="truncate">{summary}</span>
          </Button>
        }
      />
      <PopoverContent aria-label="Conta de código do gatilho" align="start" className="w-80">
        <AccountForm trigger={trigger} onDone={() => setOpen(false)} />
      </PopoverContent>
    </Popover>
  )
}

function AccountForm({ trigger, onDone }: { trigger: Trigger; onDone: () => void }) {
  const queryClient = useQueryClient()
  const choice = useAccountChoice(trigger.repoUrl, trigger.connectionId, trigger.teamId, { unattended: true })
  const save = useMutation({
    mutationFn: (connectionId: string) => api.updateTrigger(trigger.id, { connectionId }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.triggers })
      onDone()
    },
    onError: toastError("Não foi possível trocar a conta"),
  })
  if (choice.missing) {
    return (
      <p className="text-sm text-muted-foreground">
        Nenhuma outra conta é deste servidor. Conecte uma em Contas de código, no menu ao lado.
      </p>
    )
  }
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (choice.picked) save.mutate(choice.picked)
      }}
    >
      <AccountField id={`account-${trigger.id}`} choice={choice} />
      <RepoBlocked reason={choice.blocked} />
      <div className="flex flex-col gap-2 text-sm text-muted-foreground">
        <p>
          A troca vale também para as sandboxes das tarefas já criadas, em andamento ou concluídas, menos aquelas em que
          você escolheu outra conta.
        </p>
        <p>Além de quem você liberou, só o usuário da conta nova aciona o gatilho.</p>
      </div>
      <Button
        type="submit"
        size="sm"
        className="self-start pointer-coarse:h-11"
        disabled={!choice.picked || choice.blocked !== "" || save.isPending}
      >
        Salvar
      </Button>
    </form>
  )
}
