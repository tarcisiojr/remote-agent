import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { api, type NetworkHost } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Libera um destino e avisa se ele aceita envio de arquivos. */
export function useAllowHost(onDone?: () => void) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (host: string) => api.allowNetworkHost(host),
    onSuccess: async (host: NetworkHost) => {
      toast.success(`${host.host} liberado`, {
        description: host.acceptsUploads
          ? "Este destino aceita envio de arquivos: dados das sandboxes podem sair por ele."
          : "Vale para todas as sandboxes em até 15 segundos.",
      })
      onDone?.()
      await refreshNetwork(queryClient)
    },
    onError: toastError("Não foi possível liberar"),
  })
}

/** Remove um destino liberado na tela, ou desliga um da instalação. */
export function useRemoveHost() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (host: string) => api.removeNetworkHost(host),
    onSuccess: () => refreshNetwork(queryClient),
    onError: toastError("Não foi possível mudar o destino"),
  })
}

function refreshNetwork(queryClient: ReturnType<typeof useQueryClient>) {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: queryKeys.networkHosts }),
    queryClient.invalidateQueries({ queryKey: queryKeys.networkBlocks }),
  ])
}
