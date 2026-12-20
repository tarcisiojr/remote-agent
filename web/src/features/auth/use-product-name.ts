import { useQuery } from "@tanstack/react-query"

import { api } from "@/lib/api"

/** Nome do produto: o do tema da empresa ou o padrão. */
export function useProductName(): string {
  const { data } = useQuery({
    queryKey: ["product-name"],
    queryFn: () => api.getProductName(),
    staleTime: Infinity,
    retry: false,
  })
  return data || "Remote Agents"
}
