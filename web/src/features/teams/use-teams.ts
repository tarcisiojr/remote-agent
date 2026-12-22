import { useMe } from "@/features/auth/auth-gate"
import type { MyTeam } from "@/lib/api"
import { allows } from "@/lib/permissions"

/** Times em que a pessoa pode pôr o que cria. */
export function useShareTeams(): MyTeam[] {
  return useMe().teams.filter((t) => allows(t, "team:share"))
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
