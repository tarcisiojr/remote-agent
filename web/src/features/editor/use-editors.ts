import { useQuery } from "@tanstack/react-query"

import { canOpenSessions, type SandboxView } from "@/features/sessions/model"
import { api } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { useWebEditor } from "./use-web-editor"

const REFRESH_MS = 30_000
/** Com o passo a passo aberto, a pessoa espera ver a máquina dela aparecer. */
const WAITING_MS = 3_000

/** O que o botão "Abrir no editor" mostra: se há alguma forma de abrir, e quantos editores estão em uso. */
export function useOpenInEditor(sandbox: SandboxView | null) {
  const machine = useEditors(sandbox)
  const browser = useWebEditor(sandbox)
  return {
    usable: machine.usable || browser.usable || browser.open,
    connected: machine.connected + (browser.open ? 1 : 0),
  }
}

/** Os editores ligados à sandbox de quem pede, e se dá para ligar algum. */
export function useEditors(sandbox: SandboxView | null, waiting = false) {
  const query = useQuery({
    queryKey: queryKeys.sandboxEditors(sandbox?.id ?? ""),
    queryFn: () => api.getSandboxEditors(sandbox?.id ?? ""),
    enabled: !!sandbox && allows(sandbox, "sandbox:editor") && canOpenSessions(sandbox),
    refetchInterval: waiting ? WAITING_MS : REFRESH_MS,
  })
  const accesses = query.data?.accesses ?? []
  return {
    query,
    /** As máquinas com alguma conexão aberta agora. */
    connected: accesses.filter((a) => a.connections > 0).length,
    /** Proibido e sem ninguém para cortar, não há o que mostrar. */
    usable: !!query.data && (query.data.allowed.value || accesses.length > 0),
  }
}
