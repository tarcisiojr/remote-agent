import { useQuery } from "@tanstack/react-query"
import { TriangleAlertIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

/** Os logins dos agentes da pessoa; consulta em segundo plano. */
export function useAgentLogins() {
  return useQuery({
    queryKey: queryKeys.agentLogins,
    queryFn: () => api.getAgentLogins(),
    refetchInterval: 15_000,
  })
}

/** Faixa de quando um login mudou de conta: nada da pessoa liga até ela responder. */
export function AgentLoginNotice({ onAnswer }: { onAnswer: () => void }) {
  const { data } = useAgentLogins()
  const asked = data?.confirm.value ? data.items.filter((l) => l.state === "asked") : []
  return (
    // A região já está na tela antes da pergunta: é assim que o leitor de tela a anuncia.
    <div role="status">
      {asked.length > 0 && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b border-border bg-card px-4 py-2 text-sm">
          <TriangleAlertIcon
            aria-hidden
            className="mt-0.5 size-4 shrink-0 self-start text-warning sm:mt-0 sm:self-center"
          />
          <p className="min-w-0 flex-1 basis-64 text-pretty">
            <span className="font-medium">
              O login do {asked.map((l) => l.name).join(" e do ")} mudou de conta. Foi você?
            </span>{" "}
            Nenhuma sandbox sua liga até você responder.
          </p>
          <Button size="sm" className="ml-7 sm:ml-0 pointer-coarse:h-11" onClick={onAnswer}>
            Conferir
          </Button>
        </div>
      )}
    </div>
  )
}
