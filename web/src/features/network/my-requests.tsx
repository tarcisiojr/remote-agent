import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleCheckIcon, CircleSlashIcon, ClockIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { api, type NetworkRequest } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Os pedidos da pessoa para o blueprint e para o time. */
export function useMyRequests({ blueprintId, teamId }: { blueprintId?: string; teamId?: string }): NetworkRequest[] {
  const requests = useQuery({ queryKey: queryKeys.networkRequests, queryFn: () => api.listNetworkRequests() })
  return requests.data?.filter((r) => r.mine && (r.teamId ? r.teamId === teamId : r.blueprintId === blueprintId)) ?? []
}

/** Os pedidos da pessoa, com a resposta de cada um. */
export function MyRequests({
  blueprintId,
  teamId,
  onDone,
}: {
  blueprintId?: string
  teamId?: string
  onDone: () => void
}) {
  const queryClient = useQueryClient()
  const withdraw = useMutation({
    mutationFn: (id: string) => api.withdrawNetworkRequest(id),
    onSuccess: async () => {
      onDone()
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.network }),
        queryClient.invalidateQueries({ queryKey: queryKeys.blueprintNetworks }),
        queryClient.invalidateQueries({ queryKey: queryKeys.sandboxNetworks }),
      ])
    },
    onError: toastError("Não foi possível retirar o pedido"),
  })
  const mine = useMyRequests({ blueprintId, teamId })
  if (mine.length === 0) return null
  return (
    <section className="flex flex-col gap-2">
      <h3 className="text-sm font-medium">Seus pedidos</h3>
      <ul aria-label="Seus pedidos" className="flex flex-col divide-y divide-border border-y border-border">
        {mine.map((r) => (
          <li key={r.id} className="flex items-center gap-3 py-2">
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="font-mono text-sm break-all">{r.host}</span>
              {/* Com os dois à vista, cada pedido diz para quem é. */}
              {blueprintId && teamId && (
                <span className="text-xs wrap-anywhere text-muted-foreground">
                  {r.teamId ? `Para o time ${r.team}` : `Para o blueprint ${r.blueprint}`}
                </span>
              )}
              <Answer request={r} />
            </div>
            {r.status === "pending" && (
              <Button
                variant="ghost"
                size="sm"
                className="ml-auto shrink-0 pointer-coarse:h-11"
                aria-label={`Retirar o pedido de ${r.host}`}
                disabled={withdraw.isPending}
                onClick={() => withdraw.mutate(r.id)}
              >
                Retirar
              </Button>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}

function Answer({ request: r }: { request: NetworkRequest }) {
  const Icon = r.status === "approved" ? CircleCheckIcon : r.status === "pending" ? ClockIcon : CircleSlashIcon
  const text = {
    pending: "Aguardando quem administra",
    approved: r.outsideList ? "Aprovado, mas fora da lista deste blueprint" : "Aprovado",
    rejected: "Recusado",
    expired: "Venceu sem resposta",
  }[r.status]
  return (
    <span className="flex gap-1 text-xs text-muted-foreground">
      <Icon aria-hidden className="mt-px size-3.5 shrink-0" />
      <span className="break-words">
        {text}
        {r.note && `: ${r.note}`}
      </span>
    </span>
  )
}
