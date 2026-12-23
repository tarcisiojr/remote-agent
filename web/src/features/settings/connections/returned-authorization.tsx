import { useEffect, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { authorizationReturn } from "@/features/connections/authorization"
import { api, type Authorization } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmIdentity } from "./confirm-identity"

/** Como terminou a autorização de que a pessoa acabou de voltar. */
export function ReturnedAuthorization({ onChooseRepos }: { onChooseRepos: (connectionId: string) => void }) {
  const queryClient = useQueryClient()
  const [returned] = useState(() => authorizationReturn(window.location.search))
  // Fora do endereço, recarregar a página não repete o resultado.
  useEffect(() => {
    if (returned) window.history.replaceState(null, "", window.location.pathname)
  }, [returned])
  const id = returned?.id ?? ""
  const key = queryKeys.authorization(id)
  const result = useQuery({
    queryKey: key,
    queryFn: () => api.getAuthorization(id),
    enabled: id !== "",
    staleTime: Infinity,
    retry: false,
  })
  const settle = (next: Authorization) => queryClient.setQueryData(key, next)
  // Confirmar também fecha a janela, e fechá-la é desistir: só vale a primeira escolha.
  const decided = useRef(false)
  const confirm = useMutation({
    mutationFn: () => api.confirmAuthorization(id),
    onSuccess: settle,
    onError: (err) => {
      decided.current = false
      toastError("Não foi possível trocar a identidade")(err)
    },
  })
  const cancel = useMutation({
    mutationFn: () => api.cancelAuthorization(id),
    onSettled: () => settle({ state: "failed", message: "Você desistiu da troca, e a conta continua como estava." }),
  })

  const connected = result.data?.state === "connected" ? result.data.connection : undefined
  useEffect(() => {
    if (!connected) return
    toast.success(`Conectado como @${connected.username}`, { id: "connection-authorized" })
    void queryClient.invalidateQueries({ queryKey: queryKeys.connections })
    if (!connected.repositories.all && connected.repositories.only.length === 0) onChooseRepos(connected.id)
  }, [connected, onChooseRepos, queryClient])

  const failed =
    returned?.error || (result.isError ? result.error.message : result.data?.state === "failed" && result.data.message)
  return (
    <>
      {failed && (
        <Alert className="max-w-2xl">
          <CircleAlertIcon aria-hidden />
          <AlertTitle>A conta não foi conectada</AlertTitle>
          <AlertDescription className="first-letter:uppercase">{failed}</AlertDescription>
        </Alert>
      )}
      <ConfirmIdentity
        title="Esta conta passa a ser outra?"
        message={
          result.data?.state === "confirm" && !confirm.isPending && !cancel.isPending ? (result.data.message ?? "") : ""
        }
        action="Trocar a identidade"
        onCancel={() => {
          if (!decided.current) cancel.mutate()
        }}
        onConfirm={() => {
          decided.current = true
          confirm.mutate()
        }}
      >
        As sandboxes e os gatilhos que a usam passam a agir com a identidade nova. Para manter os dois, cancele e
        conecte outra conta.
      </ConfirmIdentity>
    </>
  )
}
