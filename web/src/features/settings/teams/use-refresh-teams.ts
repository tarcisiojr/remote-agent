import { useQueryClient } from "@tanstack/react-query"

import { queryKeys } from "@/lib/query-keys"

/** Mudanças em times também mudam o que a própria pessoa pode fazer, e as regras, quais imagens valem. */
export function useRefreshTeams() {
  const queryClient = useQueryClient()
  return () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: queryKeys.organization }),
      queryClient.invalidateQueries({ queryKey: queryKeys.teams }),
      queryClient.invalidateQueries({ queryKey: queryKeys.me }),
      queryClient.invalidateQueries({ queryKey: queryKeys.policy }),
      queryClient.invalidateQueries({ queryKey: queryKeys.blueprints }),
    ])
}
