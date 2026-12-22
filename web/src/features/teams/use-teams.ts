import { useQuery } from "@tanstack/react-query"

import { useMe } from "@/features/auth/auth-gate"
import { api, type MyTeam } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"

/** Times em que a pessoa pode pôr o que cria. */
export function useShareTeams(): MyTeam[] {
  return useMe().teams.filter((t) => allows(t, "team:share"))
}

/** As regras da organização e, com um time, as dele. */
function usePolicies(teamId: string, enabled = true) {
  const organization = useQuery({ queryKey: queryKeys.organization, queryFn: () => api.getOrganization(), enabled })
  const inTeam = teamId !== ""
  const teams = useQuery({ queryKey: queryKeys.teams, queryFn: () => api.listTeams(), enabled: enabled && inTeam })
  return { organization: organization.data?.policy, team: teams.data?.find((t) => t.id === teamId)?.policy }
}

/** Se os maintainers do time agem no que é dos colegas: vale a regra mais restrita, a dele ou a da organização. */
export function useMaintainersEdit(teamId: string): boolean {
  const { organization, team } = usePolicies(teamId, teamId !== "")
  return !!organization?.maintainersEdit && !!team?.maintainersEdit
}

/** Se um gatilho pode aceitar comandos de quem só move cartões no quadro. */
export function useBoardMovers(teamId: string): boolean {
  const { organization, team } = usePolicies(teamId)
  return !!organization?.boardMovers && (teamId === "" || (!!team && !team.noBoardMovers))
}

/**
 * De quem é um recurso, quando não é óbvio: o dono, se é outra pessoa, e o time.
 * O administrador vê recursos de times de que não participa, sem o nome deles.
 */
export function useOrigin(): (resource: { ownerId?: string; ownerName?: string; teamId?: string }) => string {
  const me = useMe()
  return ({ ownerId, ownerName, teamId }) => {
    const team = me.teams.find((t) => t.id === teamId)
    const owner = ownerId && ownerId !== me.id ? ownerName || "outra pessoa" : ""
    return [owner && `de ${owner}`, team && `time ${team.name}`].filter(Boolean).join(" · ")
  }
}
