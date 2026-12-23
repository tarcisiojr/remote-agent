import { useMutation, useQueryClient } from "@tanstack/react-query"

import { api, type BlueprintUpkeep, type BlueprintUpkeepRequest } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Domingo, às 3h: a data de quem ainda não escolheu uma. */
const DEFAULT_CRON = "0 3 * * 0"

/** O pedido que mantém tudo como está, menos o que se passa. */
function requestOf(upkeep: BlueprintUpkeep, change: Partial<BlueprintUpkeepRequest>): BlueprintUpkeepRequest {
  const { test, refresh, onFix, workspace, cron, timeZone, repoUrl = "", branch = "", connectionId, inForce } = upkeep
  return {
    test,
    refresh,
    onFix,
    workspace,
    cron: cron || DEFAULT_CRON,
    timeZone: timeZone || Intl.DateTimeFormat().resolvedOptions().timeZone,
    repoUrl,
    branch,
    connectionId,
    filesDigest: inForce?.digest, // o que a tela mostrou
    ...change,
  }
}

/** Muda parte da manutenção de um blueprint. */
export function useSaveUpkeep(blueprintId: string, upkeep: BlueprintUpkeep) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (change: Partial<BlueprintUpkeepRequest>) => api.setUpkeep(blueprintId, requestOf(upkeep, change)),
    onSuccess: (saved) => queryClient.setQueryData(queryKeys.upkeep(blueprintId), saved),
    onError: (err) => {
      toastError("Não foi possível mudar a manutenção")(err)
      // Os arquivos em vigor podem ser outros: a pessoa os lê antes de tentar de novo.
      return queryClient.invalidateQueries({ queryKey: queryKeys.upkeep(blueprintId) })
    },
  })
}
