import { useQuery } from "@tanstack/react-query"

import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

/** Blueprints propostos pelos agentes do usuário; consulta em segundo plano. */
export function useProposals() {
  return useQuery({ queryKey: queryKeys.proposals, queryFn: () => api.listProposals(), refetchInterval: 10_000 })
}

/** Texto do contador de propostas para leitores de tela e dica. */
export function proposalsLabel(count: number): string {
  return count === 1 ? "1 blueprint aguarda sua aprovação" : `${count} blueprints aguardam sua aprovação`
}
