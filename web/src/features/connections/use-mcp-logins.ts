import { useQuery } from "@tanstack/react-query"

import { api, type OwnMcpLogin } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

const STOPPED_EVERY = 60_000

/** As conexões a servidores MCP que pararam e esperam a pessoa, conferidas de tempos em tempos. */
export function useStoppedMcpLogins(): OwnMcpLogin[] {
  const { data } = useQuery({
    queryKey: queryKeys.mcpLogins,
    queryFn: () => api.listMcpLogins(),
    refetchInterval: STOPPED_EVERY,
  })
  return (data ?? []).filter((l) => !l.idle && l.state !== "connected")
}
