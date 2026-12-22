import { useEffect, useRef } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { api, type SessionShare } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { watchingText } from "@/lib/sharing"
import { toastError } from "@/lib/toast-error"

/** Com convites em vigor, quem entrou ou saiu aparece neste intervalo. */
const PRESENCE_MS = 5_000
const RECEIVED_MS = 15_000

/** Com quem a sessão está compartilhada, e o que a política deixa oferecer. Só para o dono. */
export function useSessionShares(sandboxId: string, session: string, enabled = true) {
  return useQuery({
    queryKey: queryKeys.sessionShares(sandboxId, session),
    queryFn: () => api.getSessionShares(sandboxId, session),
    enabled,
    refetchInterval: ({ state }) => (state.data?.shares.length ? PRESENCE_MS : false),
  })
}

/** Encerra um convite, ou todos os da sessão. */
export function useStopSharing(sandboxId: string, session: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (share?: SessionShare) =>
      share ? api.stopShare(sandboxId, share.id) : api.stopSharing(sandboxId, session),
    onSuccess: (_, share) =>
      toast.success(share ? `${share.name} não vê mais a sessão` : "A sessão não está mais compartilhada"),
    onError: toastError("Não foi possível parar de compartilhar"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.sessionShares(sandboxId, session) }),
  })
}

/** Sessões de outras pessoas que esta pode acompanhar. */
export function useSharedSessions() {
  return useQuery({
    queryKey: queryKeys.sharedSessions,
    queryFn: () => api.listSharedSessions(),
    refetchInterval: RECEIVED_MS,
  })
}

/** Avisa quando alguém começa a ver a sessão, uma vez por convite: reconectar não repete. */
export function useArrivals(shares: SessionShare[] | undefined) {
  const seen = useRef(new Set<string>())
  useEffect(() => {
    const arrived = (shares ?? []).filter((s) => s.watching && !seen.current.has(s.id))
    arrived.forEach((s) => seen.current.add(s.id))
    if (arrived.length > 0) {
      toast.info(watchingText(arrived.map((s) => s.name)), { description: "Vê tudo o que aparecer nesta tela." })
    }
  }, [shares])
}
