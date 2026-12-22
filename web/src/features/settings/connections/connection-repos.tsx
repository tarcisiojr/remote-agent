import { RepoRuleForm } from "@/features/connections/repo-rule-form"
import { api, type Connection } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { hostOf } from "@/lib/scm"
import { UsageDetails, type UsageLinks } from "./usage-details"

export const ALL_LABEL = "Todos os que o token alcança"

/** Em quais repositórios a plataforma usa a conta. */
export function ConnectionRepos({
  connection: c,
  links,
  onClose,
}: {
  connection: Connection
  links: UsageLinks
  onClose: () => void
}) {
  return (
    <RepoRuleForm
      rule={c.repositories}
      allLabel={ALL_LABEL}
      autoFocus={!c.repositories.all && c.repositories.only.length === 0}
      accounts={[c]}
      host={hostOf(c.baseUrl) ?? undefined}
      impact={(rule) => api.getConnectionImpact(c.id, rule)}
      renderImpact={(usage) => (
        <UsageDetails
          usage={usage}
          title="Continuam abertos, mas perdem o acesso ao repositório:"
          empty="Nada do que usa esta conta perde o repositório."
          {...links}
        />
      )}
      queryKey={queryKeys.connections}
      save={(repositories) => api.updateConnection(c.id, { repositories })}
      onCancel={onClose}
    />
  )
}
