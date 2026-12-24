import { api, type Team, type TeamPolicy, type TeamProfilePolicy } from "@/lib/api"
import { ALL_REPOS } from "@/lib/repo-rule"

/** Só a organização as define: num time, o servidor as recusa. */
type OrganizationOnly = "login" | "teamAccounts" | "teamAccountsAnyRepo" | "boardMovers" | "personalTokensOff"

/**
 * As regras que a cópia de um time leva. Pessoas, administradores e o que é do time
 * ficam. Regra nova em TeamPolicy não compila até entrar aqui: esquecida, a cópia
 * de um time restrito nasceria sem a restrição.
 */
export function teamPolicyCopy(policy: TeamPolicy): TeamPolicy {
  const {
    maintainersEdit,
    noWebhooks,
    noTeamAccounts,
    noBoardMovers,
    limits,
    authorship,
    sharing,
    git,
    sandbox,
    blueprints,
    review,
    fix,
    recording,
    split,
  } = policy
  const copy = {
    maintainersEdit,
    noWebhooks,
    noTeamAccounts,
    noBoardMovers,
    limits,
    authorship,
    sharing,
    git,
    sandbox,
    blueprints,
    review,
    fix,
    recording,
    split,
  }
  return copy satisfies Record<Exclude<keyof TeamPolicy, OrganizationOnly>, unknown>
}

const profilePolicyCopy = ({
  personalSkills,
  commands,
  personalPlaybooks,
  personalMcp,
  mcpLogins,
}: TeamProfilePolicy): TeamProfilePolicy => ({
  personalSkills,
  commands,
  personalPlaybooks,
  personalMcp,
  mcpLogins,
})

/**
 * Cria um time com as regras de outro. Lê tudo antes de criar; se uma regra não
 * gravar, o time novo fica, sem ninguém dentro, e o erro diz o que conferir.
 */
export async function copyTeam(from: Team, name: string): Promise<Team> {
  const [repos, profile] = await Promise.all([api.getTeamRepos(from.id), api.getTeamProfilePolicy(from.id)])
  const team = await api.createTeam(name)
  try {
    await api.updateTeam(team.id, { name: team.name, policy: teamPolicyCopy(from.policy) })
    if (!repos.all) await api.setTeamRepos(team.id, { all: false, only: repos.only, previous: ALL_REPOS })
    await api.setTeamProfilePolicy(team.id, profilePolicyCopy(profile))
  } catch (err) {
    const reason = err instanceof Error ? ` ${err.message}` : ""
    throw new Error(
      `${team.name} foi criado, mas sem todas as regras. Confira-as antes de pôr pessoas nele, ou apague-o.${reason}`,
      { cause: err }
    )
  }
  return team
}
