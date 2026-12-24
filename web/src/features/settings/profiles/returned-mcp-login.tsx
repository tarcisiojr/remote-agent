import { useEffect, useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { authorizationReturn } from "@/features/connections/authorization"
import { api, type McpAuthorization } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

/** Como terminou o login num servidor MCP de que a pessoa acabou de voltar. */
export function ReturnedMcpLogin({ onServer }: { onServer: (of: McpAuthorization) => void }) {
  const queryClient = useQueryClient()
  const [returned] = useState(() => authorizationReturn(window.location.search, "mcp_login"))
  // Fora do endereço, recarregar a página não repete o resultado.
  useEffect(() => {
    if (returned) window.history.replaceState(null, "", window.location.pathname)
  }, [returned])
  const id = returned?.id ?? ""
  const result = useQuery({
    queryKey: queryKeys.mcpAuthorization(id),
    queryFn: () => api.getMcpAuthorization(id),
    enabled: id !== "",
    staleTime: Infinity,
    retry: false,
  })
  const ended = result.data
  useEffect(() => {
    if (!ended) return
    // O perfil do servidor é onde a pessoa vê o estado, e tenta de novo se precisar.
    onServer(ended)
    if (ended.state !== "connected") return
    toast.success(`Conectado a ${ended.server}`, {
      id: "mcp-connected",
      description: "Os agentes das suas sandboxes já podem usá-lo.",
    })
    void queryClient.invalidateQueries({ queryKey: queryKeys.profiles })
  }, [ended, onServer, queryClient])

  const failed = returned?.error || result.error?.message || (ended?.state === "failed" ? ended.message : "")
  if (!failed) return null
  return (
    <Alert className="max-w-2xl">
      <CircleAlertIcon aria-hidden />
      <AlertTitle>{ended ? `Você não se conectou a ${ended.server}` : "O login não foi concluído"}</AlertTitle>
      <AlertDescription className="first-letter:uppercase">{failed}</AlertDescription>
    </Alert>
  )
}
