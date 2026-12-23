import { useQuery } from "@tanstack/react-query"
import { InfoIcon } from "lucide-react"

import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Skeleton } from "@/components/ui/skeleton"
import { LoadError } from "@/features/settings/load-error"
import type { SandboxView } from "@/features/sessions/model"
import { api, type SandboxVariable, type VariableScope } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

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
  const list = useQuery({
    queryKey: queryKeys.sandboxVariables(sandbox.id),
    queryFn: () => api.getSandboxVariables(sandbox.id),
    enabled: open,
  })
  const data = list.data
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
        {data?.items.length === 0 && <p className="text-sm">Nenhuma variável sua ou do time chega a esta sandbox.</p>}
        {!!data?.items.length && (
          <ul aria-label="Variáveis da sandbox" className="flex flex-col divide-y divide-border border-y border-border">
            {data.items.map((v) => (
              <li key={v.name} className="flex flex-col gap-0.5 py-2">
                <span className="font-mono text-sm break-all">{v.name}</span>
                <span className="text-sm">{FROM[v.from.scope]}</span>
                {v.over.length > 0 && (
                  <span className="text-xs text-pretty text-muted-foreground">{whyNotUsed(v)}</span>
                )}
              </li>
            ))}
          </ul>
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
