import { useInfiniteQuery } from "@tanstack/react-query"

import { useDebounced } from "@/hooks/use-debounced"
import { api } from "@/lib/api"
import type { Connection, RepoFound } from "@/lib/api/types"
import { queryKeys } from "@/lib/query-keys"
import { isAddress } from "@/lib/repo-rule"

/** O limite do servidor para o termo. */
const MAX_TERM = 100

/** Próxima página de cada conta que ainda tem o que mostrar. */
type Pages = Record<string, number>

export interface RepoSearchState {
  /** Há em que procurar, e o que foi digitado é um termo. */
  searches: boolean
  /** O texto mudou e a resposta dele ainda não chegou. */
  pending: boolean
  found: RepoFound[]
  /** Contas que não responderam na última vez, com o motivo. */
  failures: { name: string; message: string }[]
  hasMore: boolean
  loadingMore: boolean
  /** Continua onde cada conta parou; a que falhou é procurada de novo. */
  loadMore: () => void
  /** Só falta tentar de novo as que falharam. */
  onlyFailures: boolean
  /** Uma conta tem repositórios demais, e alguns não foram procurados. */
  cut: boolean
}

/** Procura em todas as contas de uma vez: quem digita não precisa saber em qual delas está. */
export function useRepoSearch(
  text: string,
  { accounts, teamId = "", enabled }: { accounts: Connection[]; teamId?: string; enabled: boolean }
): RepoSearchState {
  const settled = useDebounced(text)
  const term = settled.trim()
  // Um endereço já diz o que a pessoa quer: a lista só cobriria o resto do formulário.
  const searches = accounts.length > 0 && !isAddress(text) && !isAddress(term) && term.length <= MAX_TERM
  const query = useInfiniteQuery({
    queryKey: queryKeys.repoSearch(
      term,
      accounts.map((c) => c.id),
      teamId
    ),
    enabled: enabled && searches,
    initialPageParam: Object.fromEntries(accounts.map((c) => [c.id, 1])) as Pages,
    queryFn: async ({ pageParam }) => {
      const asked = accounts.filter((c) => c.id in pageParam)
      const answers = await Promise.allSettled(
        asked.map((c) => api.searchRepositories(c.id, { term, page: pageParam[c.id], teamId }, c.teamId))
      )
      const page = {
        found: [] as RepoFound[],
        failures: [] as RepoSearchState["failures"],
        next: {} as Pages,
        cut: false,
      }
      answers.forEach((answer, i) => {
        const { id, name } = asked[i]
        if (answer.status === "rejected") {
          page.failures.push({ name, message: (answer.reason as Error).message })
          page.next[id] = pageParam[id]
          return
        }
        page.found.push(...answer.value.items)
        page.cut ||= !!answer.value.more
        if (answer.value.nextPage) page.next[id] = answer.value.nextPage
      })
      return page
    },
    getNextPageParam: ({ next }) => (Object.keys(next).length > 0 ? next : undefined),
  })
  const pages = query.data?.pages ?? []
  const last = pages.at(-1)
  // Duas contas podem alcançar o mesmo repositório: basta uma liberá-lo.
  const found = new Map<string, RepoFound>()
  for (const repo of pages.flatMap((p) => p.found)) {
    const same = found.get(repo.name)
    found.set(repo.name, same?.allowed ? same : repo)
  }
  return {
    searches,
    pending: enabled && searches && (settled !== text || query.isPending),
    found: [...found.values()],
    failures: last?.failures ?? [],
    onlyFailures: !!last && last.failures.length === Object.keys(last.next).length,
    cut: pages.some((p) => p.cut),
    hasMore: query.hasNextPage,
    loadingMore: query.isFetchingNextPage,
    loadMore: () => void query.fetchNextPage(),
  }
}
