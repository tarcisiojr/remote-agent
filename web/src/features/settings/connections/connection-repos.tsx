import { RepoRuleForm } from "@/features/connections/repo-rule-form"
import { TeamReach } from "@/features/connections/team-reach"
import { api, type Connection } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { hostOf } from "@/lib/scm"
import { UsageDetails, type UsageLinks } from "./usage-details"

export const ALL_LABEL = "Todos os que a conta alcança"

/** Em quais repositórios a plataforma usa a conta. */
export function ConnectionRepos({
  connection: c,
  links,
  people,
  anyRepo,
  onClose,
}: {
  connection: Connection
  links: UsageLinks
  people: number
  anyRepo: boolean
  onClose: () => void
}) {
  return (
    <RepoRuleForm
      rule={c.repositories}
      allLabel={ALL_LABEL}
      onlyList={!anyRepo || c.auth === "installation"}
      byRepo={c.auth === "installation"}
      notice={c.teamId && <TeamReach people={people} />}
      autoFocus={!c.repositories.all && c.repositories.only.length === 0}
      accounts={[c]}
      host={hostOf(c.baseUrl) ?? undefined}
      impact={(rule) => api.getConnectionImpact(c.id, rule, c.teamId)}
      renderImpact={(usage) => (
        <UsageDetails
          usage={usage}
          title="Continuam abertos, mas perdem o acesso ao repositório:"
          empty="Nada do que usa esta conta perde o repositório."
          {...links}
        />
      )}
      queryKey={queryKeys.connections}
      save={(repositories) => api.updateConnection(c.id, { repositories }, c.teamId)}
      onCancel={onClose}
    />
  )
}
