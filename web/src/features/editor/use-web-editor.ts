import { useQuery } from "@tanstack/react-query"

import { canOpenSessions, type SandboxView } from "@/features/sessions/model"
import { api } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"

const REFRESH_MS = 30_000
/** Com a janela aberta, a pessoa espera ver o editor ficar pronto ou acabar. */
const WATCHING_MS = 2_000

/** O editor no navegador da sandbox de quem pede, e se dá para abrir um. */
export function useWebEditor(sandbox: SandboxView | null, watching = false) {
  const on = !!sandbox && canOpenSessions(sandbox)
  const query = useQuery({
    queryKey: queryKeys.webEditor(sandbox?.id ?? ""),
    queryFn: () => api.getWebEditor(sandbox?.id ?? ""),
    enabled: !!sandbox && allows(sandbox, "sandbox:web-editor") && (on || watching),
    refetchInterval: watching ? WATCHING_MS : REFRESH_MS,
  })
  const status = query.data?.editor?.status
  return {
    query,
    /** A sandbox está ligada. Depois de suspensa, só se lê por que o editor acabou. */
    on,
    /** Há um editor iniciando ou aberto. */
    open: on && (status === "starting" || status === "ready"),
    usable: on && !!query.data?.allowed.value,
  }
}
