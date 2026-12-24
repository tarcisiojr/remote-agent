import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { api, type Split } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** As tarefas divididas da pessoa. A barra lateral também as conta. */
export function useSplits() {
  return useQuery({ queryKey: queryKeys.splits, queryFn: () => api.listSplits(), refetchInterval: 10_000 })
}

export function useSplit(id: string) {
  return useQuery({ queryKey: queryKeys.split(id), queryFn: () => api.getSplit(id), refetchInterval: 5_000 })
}

/** Se uma divisão com tantas partes cabe agora nas sandboxes da pessoa. */
export function useSplitRoom(parts: number, separate: boolean) {
  return useQuery({
    queryKey: queryKeys.splitRoom(parts, separate),
    queryFn: () => api.splitRoom(parts, separate),
    placeholderData: keepPreviousData,
    refetchInterval: 15_000,
  })
}

/** Faz algo com uma tarefa dividida e a mostra como ficou. */
export function useSplitAction<A = void>(what: string, act: (arg: A) => Promise<Split | void>, onDone?: () => void) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: act,
    onSuccess: () => onDone?.(),
    onError: toastError(what),
    // Também na recusa: o que a pessoa via pode já ter mudado.
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.splits }),
        queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes }),
      ]),
  })
}
