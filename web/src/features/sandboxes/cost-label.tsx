import { useQuery } from "@tanstack/react-query"

import { DropdownMenuGroup, DropdownMenuLabel, DropdownMenuSeparator } from "@/components/ui/dropdown-menu"
import { api } from "@/lib/api"
import { formatMoney } from "@/lib/money"
import { queryKeys } from "@/lib/query-keys"
import type { SandboxView } from "../sessions/model"

/**
 * Quanto a sandbox custou, buscado quando o menu abre. Fica no fim dele: chegando
 * depois, não tira do lugar o item que a pessoa ia escolher.
 */
export function CostLabel({ sandbox }: { sandbox: SandboxView }) {
  const { data } = useQuery({
    queryKey: queryKeys.sandboxCost(sandbox.id),
    queryFn: () => api.getSandboxCost(sandbox.id),
  })
  if (data?.cost === undefined || data.currency === undefined) {
    return null
  }
  const sessions = sandbox.sessions.length
  return (
    <>
      <DropdownMenuSeparator />
      <DropdownMenuGroup>
        <DropdownMenuLabel className="text-xs font-normal text-pretty text-muted-foreground tabular-nums">
          Custou {formatMoney(data.cost, data.currency)}{" "}
          {data.keptDays ? `nos últimos ${data.keptDays} dias` : "até agora"}
          {sessions > 1 && `, em ${sessions} sessões`}
          {data.unknownResources && ". O custo real é maior: parte do tempo não tem os recursos registrados."}
        </DropdownMenuLabel>
      </DropdownMenuGroup>
    </>
  )
}
