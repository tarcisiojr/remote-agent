import { useInfiniteQuery } from "@tanstack/react-query"

import type { Page } from "@/lib/api"

/** Lista paginada por cursor: junta as páginas já carregadas e sabe pedir a próxima. */
export function usePages<T>(
  queryKey: string[],
  fetchPage: (cursor?: string) => Promise<Page<T>>,
  refetchInterval: number
) {
  const query = useInfiniteQuery({
    queryKey,
    queryFn: ({ pageParam }) => fetchPage(pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    refetchInterval,
  })
  return { ...query, items: query.data?.pages.flatMap((p) => p.items) }
}
