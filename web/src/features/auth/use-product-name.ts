import { useQuery } from "@tanstack/react-query"

import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

/** Nome do produto: o do tema da empresa ou o padrão. */
export function useProductName(): string {
  const { data } = useQuery({
    queryKey: queryKeys.productName,
    queryFn: () => api.getProductName(),
    staleTime: Infinity,
    retry: false,
  })
  return data || "Remote Agents"
}
