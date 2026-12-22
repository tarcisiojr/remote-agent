import { useQueries } from "@tanstack/react-query"

import { useMe } from "@/features/auth/auth-gate"
import { api, type MyTeam, type TeamMember } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

/**
 * Quem divide um time com a pessoa. Com teamIds, só nesses times: são os de que uma
 * sandbox é ou veio, e o que é deles fica neles.
 */
export function useColleagues(teamIds: string[]): {
  colleagues: TeamMember[]
  /** Os times em que há mais alguém. */
  teams: MyTeam[]
  isPending: boolean
  isError: boolean
} {
  const me = useMe()
  const teams = me.teams.filter((t) => teamIds.length === 0 || teamIds.includes(t.id))
  const members = useQueries({
    queries: teams.map((t) => ({ queryKey: queryKeys.teamMembers(t.id), queryFn: () => api.listTeamMembers(t.id) })),
  })
  const others = members.flatMap(({ data }) => data ?? []).filter((m) => m.userId !== me.id)
  return {
    colleagues: [...new Map(others.map((m) => [m.userId, m])).values()].sort((a, b) => a.name.localeCompare(b.name)),
    teams: teams.filter((_, i) => (members[i].data?.length ?? 0) > 1),
    isPending: members.some((m) => m.isPending),
    isError: members.some((m) => m.isError),
  }
}
