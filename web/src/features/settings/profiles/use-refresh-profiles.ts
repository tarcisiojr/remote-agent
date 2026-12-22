import { useQueryClient } from "@tanstack/react-query"

import { queryKeys } from "@/lib/query-keys"

/** Recarrega tudo o que muda quando um perfil muda: as listas, a prévia e as sandboxes. */
export function useRefreshProfiles(): () => Promise<void> {
  const queryClient = useQueryClient()
  return () => queryClient.invalidateQueries({ queryKey: queryKeys.profiles })
}
