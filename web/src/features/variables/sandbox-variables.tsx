import { useId } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { InfoIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Skeleton } from "@/components/ui/skeleton"
import { LoadError } from "@/features/settings/load-error"
import type { SandboxView } from "@/features/sessions/model"
import { api, type SandboxVariable, type TaskVariables, type VariableScope } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

const FROM: Record<VariableScope, string> = {
  own_repo: "Sua, só neste repositório",
  own: "Sua, em todos os repositórios",
  team_repo: "Do time, só neste repositório",
  team: "Do time, em todos os repositórios",
}
const LOST: Record<VariableScope, string> = {
  own_repo: "a sua deste repositório",
  own: "a sua de todos os repositórios",
  team_repo: "a do time deste repositório",
  team: "a do time de todos os repositórios",
}

/** Por que outro valor com o mesmo nome não foi usado; vazio se não havia outro. */
export function whyNotUsed({ from, over }: SandboxVariable): string {
  if (over.length === 0) return ""
  const lost = new Intl.ListFormat("pt-BR").format(over.map((o) => LOST[o.scope]))
  const fromTeam = (scope: VariableScope) => scope === "team" || scope === "team_repo"
  const reasons = [
    over.some((o) => fromTeam(o.scope) !== fromTeam(from.scope)) && "a sua vence a do time",
    over.some((o) => fromTeam(o.scope) === fromTeam(from.scope)) && "a do repositório vence a que vale em todos",
  ].filter((r) => r !== false)
  const verb = over.length === 1 ? "não foi usada" : "não foram usadas"
  return `${lost[0].toUpperCase()}${lost.slice(1)} ${verb}: ${reasons.join(", e ")}.`
}

/** Por que as variáveis da pessoa não chegam, ou só algumas; vazio se todas chegam. */
export function whyHeld({ mode, off }: TaskVariables): string {
  if (off) {
    return "As regras de segurança não deixam as tarefas de gatilhos e agendamentos receberem as suas variáveis. As do time seguem outra regra, Variáveis de time."
  }
  const team = "As do time não dependem disso: seguem a regra Variáveis de time."
  if (mode === "all") return ""
  return mode === "named"
    ? `Esta sandbox é de uma tarefa e só recebe as variáveis suas que você escolheu no gatilho ou agendamento, mais as que liberar aqui. ${team}`
    : `Esta sandbox é de uma tarefa e não recebe as suas variáveis, a não ser as que você liberar aqui. ${team}`
}

/** De onde vem cada variável que a sandbox recebe, sem os valores. */
export function SandboxVariablesDialog({
  sandbox,
  open,
  onOpenChange,
}: {
  sandbox: SandboxView
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const held = useId()
  const list = useQuery({
    queryKey: queryKeys.sandboxVariables(sandbox.id),
    queryFn: () => api.getSandboxVariables(sandbox.id),
    enabled: open,
  })
  const queryClient = useQueryClient()
  const release = useMutation({
    mutationFn: ({ name, on }: { name: string; on: boolean }) =>
      on ? api.freeSandboxVariable(sandbox.id, name) : api.holdSandboxVariable(sandbox.id, name),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.sandboxVariables(sandbox.id) }),
    onError: toastError("Não foi possível mudar o que a sandbox recebe"),
  })
  const data = list.data
  const task = data?.task
  const reason = task ? whyHeld(task) : ""
  const frees = !!task && !task.off && allows(sandbox, "sandbox:variables_free")
  const undo = (name: string) =>
    task?.freed.includes(name) &&
    allows(sandbox, "sandbox:variables_free") && (
      <Button
        variant="ghost"
        size="sm"
        className="shrink-0 pointer-coarse:h-11"
        aria-label={`Deixar de liberar ${name}`}
        disabled={release.isPending}
        onClick={() => release.mutate({ name, on: false })}
      >
        Desfazer
      </Button>
    )
  /** As liberadas que ainda não têm valor, ou que a regra segura. */
  const pending = task?.freed.filter((n) => !data?.items.some((v) => v.name === n) && !task.held.includes(n)) ?? []
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85dvh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>Variáveis da sandbox</DialogTitle>
          <DialogDescription>
            O que as sessões novas de <span className="break-words">{sandbox.label}</span> recebem agora. As já abertas
            continuam com o que tinham ao abrir.
          </DialogDescription>
        </DialogHeader>
        {list.isPending && <Skeleton className="h-20 w-full" />}
        {list.isError && !data && (
          <LoadError what="as variáveis da sandbox" error={list.error} onRetry={() => void list.refetch()} />
        )}
        {data?.outdated && (
          <Note>
            Esta sandbox é de uma versão anterior e só recebe as suas variáveis que valem em todos os repositórios. Para
            receber as outras desta lista, crie uma sandbox nova.
          </Note>
        )}
        {data?.teamOff && (
          <Note>O time tem variáveis para esta sandbox, mas elas estão desligadas nas regras de segurança.</Note>
        )}
        {reason && <Note>{reason}</Note>}
        {data?.items.length === 0 && <p className="text-sm">Nenhuma variável sua ou do time chega a esta sandbox.</p>}
        {!!data?.items.length && (
          <ul aria-label="Variáveis da sandbox" className="flex flex-col divide-y divide-border border-y border-border">
            {data.items.map((v) => (
              <li key={v.name} className="flex items-start gap-3 py-2">
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="font-mono text-sm break-all">{v.name}</span>
                  <span className="text-sm">
                    {FROM[v.from.scope]}
                    {task?.freed.includes(v.name) && ", liberada nesta sandbox"}
                  </span>
                  {v.over.length > 0 && (
                    <span className="text-xs text-pretty text-muted-foreground">{whyNotUsed(v)}</span>
                  )}
                </div>
                {undo(v.name)}
              </li>
            ))}
          </ul>
        )}
        {!!task && task.held.length + pending.length > 0 && (
          <section aria-labelledby={held} className="flex flex-col gap-1">
            <h3 id={held} className="text-sm font-medium">
              Suas, e não chegam aqui
            </h3>
            <ul aria-labelledby={held} className="flex flex-col divide-y divide-border border-y border-border">
              {[...task.held, ...pending].map((name) => (
                <li key={name} className="flex min-h-10 items-center gap-3 py-1">
                  <span className="min-w-0 flex-1">
                    <span className="font-mono text-sm break-all">{name}</span>
                    {pending.includes(name) && (
                      <span className="block text-xs text-muted-foreground">
                        Liberada, mas sem um valor que valha aqui
                      </span>
                    )}
                  </span>
                  {undo(name)}
                  {frees && !task.freed.includes(name) && (
                    <Button
                      variant="outline"
                      size="sm"
                      className="shrink-0 pointer-coarse:h-11"
                      aria-label={`Liberar ${name} nesta sandbox`}
                      disabled={release.isPending}
                      onClick={() => release.mutate({ name, on: true })}
                    >
                      Liberar
                    </Button>
                  )}
                </li>
              ))}
            </ul>
            {frees && (
              <p className="text-xs text-pretty text-muted-foreground">
                Liberar vale só nesta sandbox. O agente dela passa a ler o valor.
              </p>
            )}
          </section>
        )}
      </DialogContent>
    </Dialog>
  )
}

function Note({ children }: { children: string }) {
  return (
    <p className="flex gap-1.5 text-sm text-pretty">
      <InfoIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
      {children}
    </p>
  )
}
