import { useQuery, useQueryClient } from "@tanstack/react-query"

import { Skeleton } from "@/components/ui/skeleton"
import { RepoRuleForm } from "@/features/connections/repo-rule-form"
import { useConnections } from "@/features/connections/use-connections"
import { api, type RepoImpact, type RepoRule, type RepoRuleChange } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { LoadError } from "../load-error"

/** Repositórios que a organização libera para todos. */
export function OrganizationRepos() {
  return (
    <LevelRepos
      queryKey={queryKeys.organizationRepos}
      allLabel="Todos"
      load={() => api.getOrganizationRepos()}
      impact={(rule) => api.getOrganizationReposImpact(rule)}
      save={(change) => api.setOrganizationRepos(change)}
    />
  )
}

/** Repositórios que o time libera, dentro dos da organização. */
export function TeamRepos({ teamId }: { teamId: string }) {
  return (
    <LevelRepos
      queryKey={queryKeys.teamRepos(teamId)}
      allLabel="Todos os que a organização libera"
      load={() => api.getTeamRepos(teamId)}
      impact={(rule) => api.getTeamReposImpact(teamId, rule)}
      save={(change) => api.setTeamRepos(teamId, change)}
    />
  )
}

function LevelRepos({
  queryKey,
  allLabel,
  load,
  impact,
  save,
}: {
  queryKey: string[]
  allLabel: string
  load: () => Promise<RepoRule>
  impact: (rule: RepoRule) => Promise<RepoImpact>
  save: (change: RepoRuleChange) => Promise<RepoRule>
}) {
  const queryClient = useQueryClient()
  const accounts = useConnections().data ?? []
  const rule = useQuery({ queryKey, queryFn: load })
  if (rule.isError) {
    return <LoadError what="os repositórios" error={rule.error} onRetry={() => void rule.refetch()} />
  }
  if (rule.isPending) {
    return <Skeleton className="h-14 w-full max-w-md" />
  }
  return (
    <RepoRuleForm
      rule={rule.data}
      allLabel={allLabel}
      accounts={accounts}
      impact={impact}
      renderImpact={(i) => <p>{describeImpact(i)}</p>}
      queryKey={queryKey}
      save={async (change) => queryClient.setQueryData(queryKey, await save(change))}
    />
  )
}

/** Só quantidades: os nomes são de quem criou. */
export function describeImpact({ sandboxes, triggers, schedules }: RepoImpact): string {
  const parts = [
    count(sandboxes, "sandbox", "sandboxes"),
    count(triggers, "gatilho", "gatilhos"),
    count(schedules, "tarefa agendada", "tarefas agendadas"),
  ].filter(Boolean)
  if (parts.length === 0) return "Nada do que existe hoje perde o repositório."
  const what = parts.length > 1 ? `${parts.slice(0, -1).join(", ")} e ${parts.at(-1)}` : parts[0]
  return sandboxes + triggers + schedules === 1
    ? `${what} perde o acesso ao repositório. Nada é apagado.`
    : `${what} perdem o acesso ao repositório. Nada é apagado.`
}

function count(n: number, one: string, many: string): string {
  return n === 0 ? "" : `${n} ${n === 1 ? one : many}`
}
