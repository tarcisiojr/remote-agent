import { useMutation } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { api, type McpLoginFound, type McpServer } from "@/lib/api"
import { issuerHost } from "@/lib/mcp-servers"
import { toastError } from "@/lib/toast-error"
import { Fact } from "./fact"
import { useRefreshProfiles } from "./use-refresh-profiles"

const CLIENT: Record<McpLoginFound["client"], string> = {
  given: "com o client informado",
  document: "sozinha, pelo endereço dela",
  automatic: "sozinha, pelo cadastro automático",
  none: "não consegue: informe um client",
}

/** O login que o servidor indica, para quem cuida dele conferir antes de as pessoas se conectarem. */
export function McpLoginAddress({
  server,
  login,
  onApproved,
}: {
  server: McpServer
  login: McpLoginFound
  onApproved: () => void
}) {
  const refresh = useRefreshProfiles()
  const approve = useMutation({
    mutationFn: () => api.approveMcpIssuer(server.id, login.issuer),
    onSuccess: async () => {
      await refresh()
      toast.success("Endereço de login aprovado", { description: "Cada pessoa já pode se conectar." })
      onApproved()
    },
    onError: toastError("Não foi possível aprovar o endereço"),
  })
  return (
    <div role="group" aria-label="Endereço de login" className="flex flex-col gap-3">
      <dl className="grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
        <Fact label="Página de login">
          <span className="font-mono font-medium break-all">{login.host}</span>
        </Fact>
        <Fact label="Servidor de login">
          <span className="font-mono break-all">{login.issuer}</span>
        </Fact>
        {server.issuer && !login.approved && (
          <Fact label="Aprovado antes">
            <span className="font-mono break-all">{server.issuer}</span>
          </Fact>
        )}
        <Fact label="Permissões">
          {login.scopes.length > 0 ? (
            <span className="font-mono break-words">{login.scopes.join(", ")}</span>
          ) : (
            "as que o servidor de login decidir"
          )}
        </Fact>
        <Fact label="A plataforma se cadastra">{CLIENT[login.client]}</Fact>
      </dl>
      {!login.approved && login.client !== "none" && (
        <>
          <p className="max-w-[65ch] text-sm">
            Quem indicou este endereço foi o servidor MCP. Confira na documentação dele se é mesmo{" "}
            <span className="font-mono wrap-anywhere">{issuerHost(login.issuer)}</span> antes de aprovar: é ali que as
            pessoas vão pôr a conta delas.
            {server.issuer && " Aprovar o novo desfaz as conexões de todos."}
          </p>
          <div>
            <Button
              size="sm"
              className="pointer-coarse:h-11"
              disabled={approve.isPending}
              onClick={() => approve.mutate()}
            >
              {approve.isPending && <Spinner data-icon="inline-start" />}
              Aprovar este endereço
            </Button>
          </div>
        </>
      )}
    </div>
  )
}
