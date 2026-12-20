import { useCallback, useEffect, useMemo, useState } from "react"
import { useQuery } from "@tanstack/react-query"

import { api, type SandboxInfo } from "@/lib/api"
import { baselineSeen, markSeen, toSandboxViews, type SeenMap } from "./model"
import { loadSeen, saveSeen } from "./seen-storage"
import { queryKeys } from "@/lib/query-keys"

/** Intervalo de atualização da lista de sandboxes e sessões. */
export const SANDBOXES_REFRESH_MS = 2000

/** Sandboxes e sessões do Relay, atualizadas periodicamente. */
export function useSandboxes() {
  return useQuery({
    queryKey: queryKeys.sandboxes,
    queryFn: () => api.listSandboxes(),
    refetchInterval: SANDBOXES_REFRESH_MS,
    retry: false,
  })
}

/** Relógio que avança a cada `intervalMs`, para tempos relativos e status. */
export function useNow(intervalMs = 1000): Date {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    const id = window.setInterval(() => setNow(new Date()), intervalMs)
    return () => window.clearInterval(id)
  }, [intervalMs])
  return now
}

/** Registro de quando o dev viu cada sessão, persistido no navegador. */
export function useSeen() {
  const [seen, setSeen] = useState<SeenMap>(() => loadSeen())
  const mark = useCallback((key: string, at: Date = new Date()) => {
    setSeen((prev) => {
      const next = markSeen(prev, key, at)
      saveSeen(next)
      return next
    })
  }, [])
  /** Registra a primeira observação das sessões que ainda não têm referência. */
  const baseline = useCallback((sandboxes: SandboxInfo[]) => {
    setSeen((prev) => {
      const next = baselineSeen(prev, sandboxes)
      if (!next) {
        return prev
      }
      saveSeen(next)
      return next
    })
  }, [])
  return { seen, mark, baseline }
}

/** Combina dados, relógio e registro de vistas no modelo de exibição. */
export function useSessionViews() {
  const query = useSandboxes()
  const now = useNow()
  const { seen, mark, baseline } = useSeen()
  useEffect(() => {
    if (query.data) {
      baseline(query.data)
    }
  }, [query.data, baseline])
  const sandboxes = useMemo(() => toSandboxViews(query.data ?? [], seen, now), [query.data, seen, now])
  return { query, sandboxes, now, markSeen: mark }
}
