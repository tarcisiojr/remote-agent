import { useQuery } from "@tanstack/react-query"

import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

const REFRESH_MS = 15_000

/** Se o trabalho da sandbox pode ser passado adiante, e a oferta que espera. Só para o dono. */
export function useHandoff(sandboxId: string, enabled = true) {
  return useQuery({
    queryKey: queryKeys.handoff(sandboxId),
    queryFn: () => api.getHandoff(sandboxId),
    enabled,
    // A resposta da outra pessoa aparece com a tela aberta.
    refetchInterval: ({ state }) => (state.data?.offer ? REFRESH_MS : false),
  })
}

/** Trabalhos que outras pessoas querem passar a esta. */
export function useReceivedHandoffs() {
  return useQuery({
    queryKey: queryKeys.receivedHandoffs,
    queryFn: () => api.listHandoffs(),
    refetchInterval: REFRESH_MS,
  })
}

/** O resumo com que a sandbox nasceu, que não muda; null se ela não veio de outra pessoa. */
export function useSandboxBrief(sandboxId: string, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.sandboxBrief(sandboxId),
    queryFn: () => api.getSandboxBrief(sandboxId),
    enabled,
    staleTime: Infinity,
  })
}
