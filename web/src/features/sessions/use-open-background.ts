import { useCallback } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { api, ApiError } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

/**
 * Liga um agente em segundo plano a um terminal. Devolve false (e avisa) se
 * não der; já estar aberto conta como sucesso.
 */
export function useOpenBackground() {
  const queryClient = useQueryClient()
  return useCallback(
    async (sandboxId: string, name: string): Promise<boolean> => {
      try {
        await api.createSession(sandboxId, name)
      } catch (err) {
        if (!(err instanceof ApiError && err.status === 409)) {
          toast.error("Não foi possível abrir a sessão", {
            description: err instanceof Error ? err.message : undefined,
          })
          return false
        }
      }
      await queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })
      return true
    },
    [queryClient]
  )
}
