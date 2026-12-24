import { useMutation } from "@tanstack/react-query"

import { api, type AppOption, type AuthorizationRequest, type ConnectionOptions } from "@/lib/api"
import { leaveTo } from "@/lib/leave-to"
import { hostOf, type ScmProvider } from "@/lib/scm"
import { toastError } from "@/lib/toast-error"

/** A aplicação cadastrada no servidor de um endereço. */
export const appAt = (
  options: ConnectionOptions | undefined,
  provider: ScmProvider,
  url: string
): AppOption | undefined => options?.apps.find((a) => a.provider === provider && hostOf(a.baseUrl) === hostOf(url))

/** Leva a pessoa à página do servidor de código em que ela autoriza a plataforma. */
export function useAuthorize() {
  return useMutation({
    mutationFn: async (req: AuthorizationRequest) => leaveTo((await api.startAuthorization(req)).url),
    onError: toastError("Não foi possível abrir o servidor de código"),
  })
}

const ERRORS: Record<string, string> = {
  other: "A autorização começou em outra sessão ou com outra pessoa, e foi recusada. Comece de novo nesta.",
  session: "Sua sessão mudou enquanto você autorizava. Comece de novo.",
  expired: "A autorização venceu ou já foi usada. Comece de novo.",
}

/** O que a volta de uma autorização deixou no endereço: o id dela ou por que ela não valeu. */
export interface AuthorizationReturn {
  id: string
  error: string
}

/** `name` é o parâmetro: o de uma conta de código ou o de um servidor MCP. */
export function authorizationReturn(
  search: string,
  name: "connection" | "mcp_login" = "connection"
): AuthorizationReturn | null {
  const params = new URLSearchParams(search)
  const id = params.get(name) ?? ""
  const error = params.get(`${name}_error`)
  return id || error ? { id, error: error ? (ERRORS[error] ?? ERRORS.expired) : "" } : null
}
