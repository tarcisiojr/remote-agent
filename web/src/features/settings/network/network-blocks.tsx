import { useQuery } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"
import { useAllowHost } from "./use-network"

/** Domínios que as sandboxes tentaram e o proxy recusou, para liberar com um toque. */
export function NetworkBlocks() {
  const list = useQuery({
    queryKey: queryKeys.networkBlocks,
    queryFn: () => api.listNetworkBlocks(),
    refetchInterval: 15_000,
  })
  const allow = useAllowHost()
  const now = new Date()
  return (
    <SettingsGroupBlock title="Recusados nos últimos 7 dias">
      {list.isPending && <Skeleton className="h-10 w-full max-w-xl" />}
      {list.isError && (
        <LoadError what="os destinos recusados" error={list.error} onRetry={() => void list.refetch()} />
      )}
      {list.data?.length === 0 && (
        <p className="max-w-xl text-sm text-muted-foreground">
          Nenhum. Quando um agente tentar um destino fora da lista, ele aparece aqui.
        </p>
      )}
      {!!list.data?.length && (
        <ul className="flex max-w-xl flex-col divide-y divide-border border-y border-border">
          {list.data.map((b) => (
            <li key={b.host} className="flex items-center gap-3 py-1.5">
              <div className="flex min-w-0 flex-col">
                <span className="truncate font-mono text-sm">{b.host}</span>
                <span className="text-xs text-muted-foreground">
                  {b.count === 1 ? "1 tentativa" : `${b.count} tentativas`}, a última{" "}
                  {formatRelative(new Date(b.lastAt), now)}
                </span>
                {b.blueprints.length > 0 && (
                  <span className="text-xs break-words text-muted-foreground">
                    {b.blueprints.length === 1 ? "No blueprint" : "Nos blueprints"} {b.blueprints.join(", ")}
                  </span>
                )}
              </div>
              <Button
                variant="outline"
                size="sm"
                className="ml-auto shrink-0 pointer-coarse:h-11"
                aria-label={`Liberar ${b.host}`}
                disabled={allow.isPending}
                onClick={() => allow.mutate(b.host)}
              >
                Liberar
              </Button>
            </li>
          ))}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}
