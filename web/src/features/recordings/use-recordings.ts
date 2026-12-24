import { useEffect, useRef } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { RECORDING_ENDS } from "@/lib/recordings"
import { toastError } from "@/lib/toast-error"

/** Enquanto grava, o fim por limite ou por regra aparece neste intervalo. */
const RECORDING_MS = 5_000

/**
 * A gravação de uma sessão da pessoa, e o que a política deixa. listed é o que a lista de
 * sessões diz: a gravação pode ter começado ou parado em outra janela.
 */
export function useSessionRecording(sandboxId: string, session: string, { enabled = true, listed = false } = {}) {
  const queryClient = useQueryClient()
  const key = queryKeys.sessionRecording(sandboxId, session)
  const query = useQuery({
    queryKey: key,
    queryFn: () => api.getSessionRecording(sandboxId, session),
    enabled,
    refetchInterval: ({ state }) => (state.data?.current ? RECORDING_MS : false),
  })
  const known = !!query.data?.current
  const before = useRef(listed)
  useEffect(() => {
    if (before.current !== listed && listed !== known) {
      void queryClient.invalidateQueries({ queryKey: queryKeys.sessionRecording(sandboxId, session) })
    }
    before.current = listed
  }, [listed, known, queryClient, sandboxId, session])
  return query
}

/** Começa ou para a gravação de uma sessão. */
export function useRecordingSwitch(sandboxId: string, session: string) {
  const queryClient = useQueryClient()
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: queryKeys.sessionRecording(sandboxId, session) }),
      queryClient.invalidateQueries({ queryKey: queryKeys.recordings }),
      queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes }),
    ])
  const start = useMutation({
    mutationFn: () => api.startRecording(sandboxId, session),
    onError: toastError("Não foi possível gravar"),
    onSettled: refresh,
  })
  const stop = useMutation({
    mutationFn: () => api.stopRecording(sandboxId, session),
    onError: toastError("Não foi possível parar de gravar"),
    onSettled: refresh,
  })
  return { start, stop }
}

/** Avisa quando a gravação para, e por quê. */
export function useRecordingEnd(sandboxId: string, session: string) {
  const { data } = useSessionRecording(sandboxId, session)
  const last = useRef<string>(undefined)
  useEffect(() => {
    if (!data) return
    const ended = data.last
    if (last.current && !data.current && ended?.id === last.current && ended.end) {
      const say = ended.end === "stopped" ? toast.success : toast.warning
      say("A gravação parou", {
        description: `${ended.end === "stopped" ? "" : `${RECORDING_ENDS[ended.end]} `}Ela está em Configurações, em Gravações.`,
      })
    }
    last.current = data.current?.id
  }, [data])
}
