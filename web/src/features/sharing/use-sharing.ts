import { useEffect, useRef } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { api, type SessionShare, type SharePart, type Suggestion } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { accessRequests, watchingText } from "@/lib/sharing"
import { toastError } from "@/lib/toast-error"

/** Com convites em vigor, quem entrou ou saiu aparece neste intervalo. */
const PRESENCE_MS = 5_000
/** Com alguém no controle, o dono precisa ver logo quem é e quando acaba. */
const CONTROL_MS = 2_000
const RECEIVED_MS = 15_000

/**
 * Com quem a sessão está compartilhada, e o que a política deixa oferecer. Só para o
 * dono. waiting é quantas sugestões a lista de sessões conta: o convite pode ter sido
 * feito em outra aba, que esta não teria por que consultar.
 */
export function useSessionShares(sandboxId: string, session: string, { enabled = true, waiting = 0 } = {}) {
  return useQuery({
    queryKey: queryKeys.sessionShares(sandboxId, session),
    queryFn: () => api.getSessionShares(sandboxId, session),
    enabled,
    refetchInterval: ({ state }) => {
      const { shares = [], policy } = state.data ?? {}
      if (shares.some((s) => s.control)) return CONTROL_MS
      // O controle pode ter sido dado em outra janela, e o dono precisa vê-lo em todas.
      return waiting > 0 || shares.length > 0 || policy?.drive.value ? PRESENCE_MS : false
    },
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

/** Liga ou desliga uma parte do que estes convites mostram. */
export function useShareAccess(sandboxId: string, session: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ shares, teamId, part, on }: PartChange) =>
      Promise.all(accessRequests(shares, teamId, part, on).map((a) => api.setShareAccess(sandboxId, session, a))),
    onError: toastError("Não foi possível mudar o que o convite mostra"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.sessionShares(sandboxId, session) }),
  })
}

interface PartChange {
  shares: SessionShare[]
  /** Os convites são os de um time inteiro. */
  teamId?: string
  part: SharePart
  on: boolean
}

/** Dá o controle da sessão, ou o renova. */
export function useGiveControl(sandboxId: string, session: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ share, seconds }: { share: SessionShare; seconds: number }) =>
      api.giveControl(sandboxId, share.id, seconds),
    onError: toastError("Não foi possível dar o controle"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.sessionShares(sandboxId, session) }),
  })
}

/** Sessões de outras pessoas que esta pode acompanhar. watching: com uma delas aberta. */
export function useSharedSessions({ watching = false } = {}) {
  return useQuery({
    queryKey: queryKeys.sharedSessions,
    queryFn: () => api.listSharedSessions(),
    refetchInterval: watching ? PRESENCE_MS : RECEIVED_MS,
  })
}

/** As sugestões que a pessoa fez numa sessão de outra, com as respostas. */
export function useSuggestions(shareId: string) {
  return useQuery({
    queryKey: queryKeys.suggestions(shareId),
    queryFn: () => api.listSuggestions(shareId),
    refetchInterval: PRESENCE_MS,
  })
}

const NOTICE = "suggestions"

/** Avisa de cada sugestão nova, sem tirar o foco de onde está. */
export function useSuggestionNotice(suggestions: Suggestion[], open: boolean, onSee: () => void) {
  const seen = useRef(new Set<string>())
  // No celular, o aviso cobriria os botões do painel; e, sem sugestões, não há o que ver.
  const settled = open || suggestions.length === 0
  useEffect(() => {
    if (settled) {
      toast.dismiss(NOTICE)
    }
  }, [settled])
  useEffect(() => {
    const arrived = suggestions.filter((s) => !seen.current.has(s.id))
    arrived.forEach((s) => seen.current.add(s.id))
    if (arrived.length > 0 && !open) {
      const names = [...new Set(arrived.map((s) => s.name))]
      toast.info(names.length === 1 ? `${names[0]} sugeriu um texto` : `${arrived.length} sugestões novas`, {
        id: NOTICE,
        description: "Nada chega ao agente sem você aceitar.",
        action: { label: "Ver", onClick: onSee },
      })
    }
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
