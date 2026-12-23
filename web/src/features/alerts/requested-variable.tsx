import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { KeyRoundIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** O que a pessoa faz com o pedido de uma variável: informar o valor ou, na sandbox de uma tarefa, liberar a que ela já tem. */
export function RequestedVariable({
  sandboxId,
  name,
  onSecret,
}: {
  sandboxId: string
  name: string
  /** Abre o formulário de variáveis com o nome. */
  onSecret: () => void
}) {
  const queryClient = useQueryClient()
  const list = useQuery({
    queryKey: queryKeys.sandboxVariables(sandboxId),
    queryFn: () => api.getSandboxVariables(sandboxId),
  })
  const free = useMutation({
    mutationFn: () => api.freeSandboxVariable(sandboxId, name),
    onSuccess: async () => {
      toast.success(`${name} liberada`, { description: "Só nesta sandbox. O agente recebe um aviso na sessão." })
      await queryClient.invalidateQueries({ queryKey: queryKeys.sandboxVariables(sandboxId) })
    },
    onError: toastError("Não foi possível liberar a variável"),
  })
  const task = list.data?.task
  if (task?.off) {
    return (
      <p className="text-xs text-pretty text-muted-foreground">
        As regras de segurança não deixam as tarefas receberem as suas variáveis.
      </p>
    )
  }
  const held = task?.held.includes(name)
  // Com todas, ou já liberada, ela chega assim que tiver valor. Pelo nome, só o gatilho sabe se ela está entre as escolhidas.
  const needsFree = task && !held && task.mode !== "all" && !task.freed.includes(name)
  if (task?.freed.includes(name) && list.data?.items.some((v) => v.name === name)) {
    return <p className="text-xs text-muted-foreground">Liberada nesta sandbox.</p>
  }
  return (
    <div className="flex flex-col items-start gap-1.5">
      <Button
        size="sm"
        variant="outline"
        className="h-auto min-h-7 max-w-full py-1 text-left whitespace-normal pointer-coarse:min-h-11"
        disabled={list.isPending || free.isPending}
        onClick={() => (held ? free.mutate() : onSecret())}
      >
        <KeyRoundIcon />
        <span>
          {held ? "Liberar" : "Informar o valor de"} <span className="font-mono break-all">{name}</span>
          {held && " nesta sandbox"}
        </span>
      </Button>
      {needsFree && (
        <p className="text-xs text-pretty text-muted-foreground">
          Depois de salvar o valor, volte aqui para liberá-la{task.mode === "named" && ", se ela não chegar sozinha"}:
          esta sandbox é de uma tarefa.
        </p>
      )}
    </div>
  )
}
