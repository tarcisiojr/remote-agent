import { useQuery } from "@tanstack/react-query"

import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import type { VariableItem } from "./variables-editor"

/** As variáveis da pessoa: as que valem em todos os repositórios e as de um só, sem os valores. */
export function useOwnVariables({ enabled = true } = {}) {
  return useQuery({
    queryKey: queryKeys.secrets,
    queryFn: async (): Promise<VariableItem[]> => {
      const [everywhere, { items }] = await Promise.all([api.listSecrets(), api.listVariables()])
      return [...everywhere.map((name) => ({ id: "", name, repo: "" })), ...items].sort(
        (a, b) => a.name.localeCompare(b.name) || a.repo.localeCompare(b.repo)
      )
    },
    enabled,
  })
}
